package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const receiptChatBody = `{"model":"plain-model","max_completion_tokens":128,"stream":true,"stream_options":{"include_usage":true},"store":false,"messages":[{"role":"user","name":"guest","content":[{"type":"text","text":"https://example.invalid/just-text"}]}]}`

func scopedChatReceiptFixture(t *testing.T, raw string, run func(*gin.Context)) {
	t.Helper()
	preserveIngressPinTestPolicy(t)
	require.NoError(t, ConfigureTextOutputReservationTargets("7:chat"))
	setIngressPinTestMode(t, "off")
	router := gin.New()
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		defer common.CleanupBodyStorage(c)
		common.SetContextKey(c, constant.ContextKeyUserId, 7)
		common.SetContextKey(c, constant.ContextKeyTokenId, 11)
		run(c)
		c.Status(http.StatusNoContent)
	})
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions?token_id=99", strings.NewReader(raw))
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	router.ServeHTTP(response, request)
	require.Equal(t, http.StatusNoContent, response.Code)
}

func pinScopedChatReceiptFixture(t *testing.T, c *gin.Context) {
	t.Helper()
	mode, selected, err := PinTextOutputReservationIngress(c, types.RelayFormatOpenAI)
	require.NoError(t, err)
	require.Equal(t, "enforce", mode)
	require.True(t, selected)
}

func scopedChatReceiptRelayInfo(request *dto.GeneralOpenAIRequest) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		Request: request, OriginModelName: request.Model, IsStream: request.Stream != nil && *request.Stream,
		UserId: 7, TokenId: 11, RelayMode: relayconstant.RelayModeChatCompletions, RelayFormat: types.RelayFormatOpenAI,
	}
}

func TestScopedChatBodyReceiptMatchesActualParserAndIndependentCursor(t *testing.T) {
	previous := common.GetDiskCacheConfig()
	t.Cleanup(func() { common.SetDiskCacheConfig(previous) })
	for _, tc := range []struct {
		name string
		disk bool
	}{{"memory", false}, {"disk", true}} {
		t.Run(tc.name, func(t *testing.T) {
			disk := tc.disk
			common.SetDiskCacheConfig(common.DiskCacheConfig{Enabled: disk, ThresholdMB: 0, MaxSizeMB: 16, Path: t.TempDir()})
			scopedChatReceiptFixture(t, receiptChatBody, func(c *gin.Context) {
				pinScopedChatReceiptFixture(t, c)
				storage, err := common.GetBodyStorageLimit(c, MaxScopedTextIngressBytes)
				require.NoError(t, err)
				require.Equal(t, disk, storage.IsDisk())
				_, err = storage.Seek(3, io.SeekStart)
				require.NoError(t, err)
				receipt, err := CaptureScopedChatBodyReceipt(c, 7, 11)
				require.NoError(t, err)
				cursor, err := storage.Seek(0, io.SeekCurrent)
				require.NoError(t, err)
				require.EqualValues(t, 3, cursor)
				require.Equal(t, "plain-model", receipt.state.facts.model)
				require.EqualValues(t, 128, receipt.state.facts.outputCap)
				require.True(t, receipt.state.facts.completion)
				parsed := &dto.GeneralOpenAIRequest{}
				require.NoError(t, common.UnmarshalBodyReusableNoCopy(c, parsed))
				info := scopedChatReceiptRelayInfo(parsed)
				// Reply cancellation wrappers may derive from, but cannot replace,
				// the original request-context lineage.
				original := c.Request
				derived, cancel := context.WithCancel(original.Context())
				defer cancel()
				c.Request = original.WithContext(derived)
				_, err = storage.Seek(4, io.SeekStart)
				require.NoError(t, err)
				require.NoError(t, VerifyScopedChatBodyReceipt(c, info, receipt))
				cursor, err = storage.Seek(0, io.SeekCurrent)
				require.NoError(t, err)
				require.EqualValues(t, 4, cursor)
				c.Request = original.WithContext(context.Background())
				require.ErrorIs(t, VerifyScopedChatBodyReceipt(c, info, receipt), errScopedChatBodyIdentity)
				c.Request = original.WithContext(derived)
				cancel()
				require.ErrorIs(t, VerifyScopedChatBodyReceipt(c, info, receipt), errScopedChatBodyIdentity)
			})
		})
	}
}

func TestScopedChatBodyReceiptRejectsLossAndDTOChanges(t *testing.T) {
	scopedChatReceiptFixture(t, receiptChatBody, func(c *gin.Context) {
		pinScopedChatReceiptFixture(t, c)
		storage, err := common.GetBodyStorageLimit(c, MaxScopedTextIngressBytes)
		require.NoError(t, err)
		receipt, err := CaptureScopedChatBodyReceipt(c, 7, 11)
		require.NoError(t, err)
		for _, tc := range []struct {
			name string
			edit func(*dto.GeneralOpenAIRequest)
		}{
			{"cap value", func(r *dto.GeneralOpenAIRequest) { *r.MaxCompletionTokens++ }},
			{"same cap different field", func(r *dto.GeneralOpenAIRequest) { r.MaxTokens, r.MaxCompletionTokens = r.MaxCompletionTokens, nil }},
			{"model", func(r *dto.GeneralOpenAIRequest) { r.Model = "different-model" }},
			{"message", func(r *dto.GeneralOpenAIRequest) { r.Messages[0].Content = "substituted" }},
			{"inserted tools", func(r *dto.GeneralOpenAIRequest) { r.Messages[0].Tools = []byte(`[]`) }},
			{"unknown custom interface", func(r *dto.GeneralOpenAIRequest) { r.Messages[0].Content = receiptDoNotInvoke{} }},
			{"parsed content cache", func(r *dto.GeneralOpenAIRequest) {
				original := r.Messages[0].Content
				r.Messages[0].SetMediaContent([]dto.MediaContent{{Type: "image_url", ImageUrl: "https://example.invalid/media"}})
				r.Messages[0].Content = original
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				parsed := &dto.GeneralOpenAIRequest{}
				require.NoError(t, common.UnmarshalBodyReusableNoCopy(c, parsed))
				info := scopedChatReceiptRelayInfo(parsed)
				tc.edit(parsed)
				require.ErrorIs(t, VerifyScopedChatBodyReceipt(c, info, receipt), errScopedChatBodyStale)
			})
		}
		parsed := &dto.GeneralOpenAIRequest{}
		require.NoError(t, common.UnmarshalBodyReusableNoCopy(c, parsed))
		info := scopedChatReceiptRelayInfo(parsed)
		require.ErrorIs(t, VerifyScopedChatBodyReceipt(c, info, nil), errScopedChatBodyIdentity)
		require.ErrorIs(t, VerifyScopedChatBodyReceipt(c, info, &ScopedChatBodyReceipt{}), errScopedChatBodyIdentity)
		info.TokenId = 12
		require.ErrorIs(t, VerifyScopedChatBodyReceipt(c, info, receipt), errScopedChatBodyIdentity)
		info.TokenId, info.UserId = 11, 8
		require.ErrorIs(t, VerifyScopedChatBodyReceipt(c, info, receipt), errScopedChatBodyIdentity)
		info.UserId = 7
		require.ErrorIs(t, VerifyScopedChatBodyReceipt(c.Copy(), info, receipt), errScopedChatBodyIdentity)
		defer c.Set(common.KeyBodyStorage, storage)
		c.Set(common.KeyBodyStorage, nil)
		require.ErrorIs(t, VerifyScopedChatBodyReceipt(c, info, receipt), errScopedChatBodyStale)
		c.Set(common.KeyBodyStorage, receiptUntrustedStorage{data: []byte("x")})
		require.ErrorIs(t, VerifyScopedChatBodyReceipt(c, info, receipt), errScopedChatBodyStale)
		var typedNil *receiptUntrustedStorage
		c.Set(common.KeyBodyStorage, typedNil)
		require.ErrorIs(t, VerifyScopedChatBodyReceipt(c, info, receipt), errScopedChatBodyStale)
		replacement, err := common.CreateBodyStorage([]byte(receiptChatBody))
		require.NoError(t, err)
		defer replacement.Close()
		c.Set(common.KeyBodyStorage, replacement)
		require.ErrorIs(t, VerifyScopedChatBodyReceipt(c, info, receipt), errScopedChatBodyStale)
	})
}

func TestScopedChatBodyReceiptRejectsNonNativeBeforeReading(t *testing.T) {
	scopedChatReceiptFixture(t, receiptChatBody, func(c *gin.Context) {
		pinScopedChatReceiptFixture(t, c)
		// Reject even a nonnil pointer claimed to be BodyStorage before its
		// method implementations or the live request body can run.
		c.Set(common.KeyBodyStorage, &receiptUntrustedStorage{})
		defer c.Set(common.KeyBodyStorage, nil)
		_, err := CaptureScopedChatBodyReceipt(c, 7, 11)
		require.ErrorIs(t, err, errScopedChatBodyInvalid)
	})
}

func TestScopedChatBodyReceiptRejectsNativeBoundsAndChangedDigest(t *testing.T) {
	previous := common.GetDiskCacheConfig()
	common.SetDiskCacheConfig(common.DiskCacheConfig{})
	t.Cleanup(func() { common.SetDiskCacheConfig(previous) })
	scopedChatReceiptFixture(t, receiptChatBody, func(c *gin.Context) {
		pinScopedChatReceiptFixture(t, c)
		oversize, err := common.CreateBodyStorage(make([]byte, MaxScopedTextIngressBytes+1))
		require.NoError(t, err)
		defer oversize.Close()
		c.Set(common.KeyBodyStorage, oversize)
		_, err = CaptureScopedChatBodyReceipt(c, 7, 11)
		require.ErrorIs(t, err, errScopedChatBodyInvalid)

		body := []byte(receiptChatBody)
		storage, err := common.CreateBodyStorage(body)
		require.NoError(t, err)
		require.False(t, storage.IsDisk())
		c.Set(common.KeyBodyStorage, storage)
		receipt, err := CaptureScopedChatBodyReceipt(c, 7, 11)
		require.NoError(t, err)
		parsed := &dto.GeneralOpenAIRequest{}
		require.NoError(t, common.Unmarshal([]byte(receiptChatBody), parsed))
		info := scopedChatReceiptRelayInfo(parsed)
		// Deliberate sequential fixture violation of the storage ownership
		// contract: mutate its backing data without replacing its identity.
		index := strings.Index(receiptChatBody, "just-text")
		require.NotEqual(t, -1, index)
		copy(body[index:], "neww-text")
		require.ErrorIs(t, VerifyScopedChatBodyReceipt(c, info, receipt), errScopedChatBodyStale)
	})
}

func TestScopedChatBodyReceiptDirectFormattingSpillsNoFields(t *testing.T) {
	receipt := ScopedChatBodyReceipt{state: &scopedChatBodyReceiptState{
		ownerID: 729134, tokenID: 971345, digest: [32]byte{41, 17, 13}, facts: scopedChatBodyFacts{model: "must-not-show-model", outputCap: 476329},
	}}
	for _, value := range []any{receipt, &receipt} {
		for _, pattern := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
			require.Equal(t, scopedChatBodyReceiptLabel, fmt.Sprintf(pattern, value))
		}
	}
	require.Equal(t, scopedChatBodyReceiptLabel, receipt.String())
	require.Equal(t, scopedChatBodyReceiptLabel, receipt.GoString())

	// fmt bypasses user formatting for pointer verbs and inside its
	// invalid-verb diagnostics. These are deliberate formatter misuses, not
	// supported logging; type names and opaque addresses can still appear.
	pointerVerb, invalidWrap := "%p", "%w"
	addresses := regexp.MustCompile(`0x[0-9a-f]+`)
	pointerValueDiagnostic := fmt.Sprintf(pointerVerb, receipt)
	require.Contains(t, pointerValueDiagnostic, "%!p(")
	for _, value := range []any{receipt, &receipt} {
		wrapDiagnostic := fmt.Sprintf(invalidWrap, value)
		require.Contains(t, wrapDiagnostic, "%!w(")
		errorDiagnostic := fmt.Errorf(invalidWrap, value).Error()
		require.Contains(t, errorDiagnostic, "%!w(")
		for _, output := range []string{fmt.Sprintf(pointerVerb, value), wrapDiagnostic, errorDiagnostic} {
			output = addresses.ReplaceAllString(output, "[address]")
			for _, secret := range []string{"ownerID", "tokenID", "digest", "facts", "must-not-show-model", "729134", "971345", "476329", "[41 17 13 "} {
				require.NotContains(t, output, secret)
			}
		}
	}
}

func TestScopedChatBodyReceiptDoesNotConsumeUnselectedOrAmbiguousInput(t *testing.T) {
	ambiguous := strings.Replace(receiptChatBody, `"model":`, `"model":"extra", "\u006dodel":`, 1)
	scopedChatReceiptFixture(t, ambiguous, func(c *gin.Context) {
		_, err := CaptureScopedChatBodyReceipt(c, 7, 11)
		require.ErrorIs(t, err, errScopedChatBodyIdentity)
		_, cached := c.Get(common.KeyBodyStorage)
		require.False(t, cached)
		pinScopedChatReceiptFixture(t, c)
		_, err = CaptureScopedChatBodyReceipt(c, 7, 11)
		require.ErrorIs(t, err, errScopedChatBodyInvalid, "capture does not create storage")
		_, err = common.GetBodyStorageLimit(c, MaxScopedTextIngressBytes)
		require.NoError(t, err)
		_, err = CaptureScopedChatBodyReceipt(c, 7, 11)
		require.ErrorIs(t, err, errScopedChatBodyInvalid, "duplicate decoded model keys must refuse")
	})
}

type receiptUntrustedStorage struct {
	common.BodyStorage
	data []byte
}

func (receiptUntrustedStorage) Size() int64 { panic("must not inspect dynamic storage size") }
func (receiptUntrustedStorage) NewReader() (io.ReadCloser, error) {
	panic("must not open dynamic storage")
}

type receiptDoNotInvoke struct{}

func (receiptDoNotInvoke) MarshalJSON() ([]byte, error) { panic("must not marshal actual DTO content") }
func (receiptDoNotInvoke) String() string               { panic("must not format actual DTO content") }
