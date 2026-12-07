package service

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"reflect"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

var (
	errScopedChatBodyIdentity = errors.New("scoped chat body receipt requires the pinned authenticated request")
	errScopedChatBodyInvalid  = errors.New("scoped chat body receipt requires a bounded plain-text JSON body")
	errScopedChatBodyStale    = errors.New("scoped chat body receipt does not match the parsed request")
)

// ScopedChatBodyReceipt is opaque evidence of an observed bounded Chat body on
// the same authenticated request. It is not a sender, route-attempt, pricing,
// hold, plugin-execution, or settlement receipt. Do not serialize or log it.
// Its zero value is invalid. All consumption must be synchronous on the same
// request before any estimator, and no concurrent body or DTO edits are allowed.
// There is intentionally no caller or activation in this source unit.
type ScopedChatBodyReceipt struct {
	// Keep sensitive values one pointer deeper than the public handle. fmt
	// bad-verb diagnostics can skip methods and inspect the wrapper by value.
	state *scopedChatBodyReceiptState
}

type scopedChatBodyReceiptState struct {
	request *gin.Context
	lineage *textOutputReservationIngressLineage
	ownerID int
	tokenID int
	format  types.RelayFormat
	storage common.BodyStorage
	size    int64
	digest  [sha256.Size]byte
	facts   scopedChatBodyFacts
}

const scopedChatBodyReceiptLabel = "[scoped Chat body receipt]"

// String, GoString and Format redact direct formatting that invokes methods.
// If fmt skips methods, the outer handle contains only an opaque pointer;
// diagnostics may show a type or address. Reflective dumps, unsafe inspection,
// serialization and retaining beyond the request remain prohibited.
func (ScopedChatBodyReceipt) String() string   { return scopedChatBodyReceiptLabel }
func (ScopedChatBodyReceipt) GoString() string { return scopedChatBodyReceiptLabel }
func (ScopedChatBodyReceipt) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, scopedChatBodyReceiptLabel)
}

type scopedChatBodyFacts struct {
	model      string
	outputCap  uint
	completion bool
	stream     bool
}

// CaptureScopedChatBodyReceipt may only be used by the first trusted selected
// ingress after it has obtained the original shared storage with
// common.GetBodyStorageLimit, before any body rewrite, plugin, or side effect.
// The pin does not itself establish that ordering. This function observes and
// classifies the cached bytes itself; it does not accept caller-reported shape,
// model, cap, bytes, or storage. It never creates, seeks, or closes the storage.
func CaptureScopedChatBodyReceipt(c *gin.Context, ownerID, tokenID int) (*ScopedChatBodyReceipt, error) {
	lineage, err := scopedChatBodyLineage(c, ownerID, tokenID)
	if err != nil {
		return nil, err
	}
	storage, ok := common.CachedNativeBodyStorage(c)
	if !ok {
		return nil, errScopedChatBodyInvalid
	}
	body, err := snapshotScopedChatBody(storage)
	if err != nil {
		return nil, err
	}
	if ValidateScopedTextIngressShape(body, types.RelayFormatOpenAI) != nil {
		return nil, errScopedChatBodyInvalid
	}
	_, facts, err := decodeScopedChatBodyDTO(body)
	if err != nil {
		return nil, err
	}
	return &ScopedChatBodyReceipt{state: &scopedChatBodyReceiptState{
		request: c, lineage: lineage, ownerID: ownerID, tokenID: tokenID, format: types.RelayFormatOpenAI,
		storage: storage, size: int64(len(body)), digest: sha256.Sum256(body), facts: facts,
	}}, nil
}

// VerifyScopedChatBodyReceipt compares the current typed RelayInfo with a fresh
// safe projection of the exact original decoded bytes. A missing or non-matching
// receipt must refuse, never Pin again or fall back to ordinary billing. Success
// only proves this body/DTO seam; callers still need the independent sender,
// attempt and accounting gates. In particular, no result permits bypassing
// mandatory moderation or grants authority to send or charge.
func VerifyScopedChatBodyReceipt(c *gin.Context, info *relaycommon.RelayInfo, receipt *ScopedChatBodyReceipt) error {
	if receipt == nil || receipt.state == nil || c == nil || info == nil {
		return errScopedChatBodyIdentity
	}
	state := receipt.state
	if state.request != c || state.lineage == nil ||
		info.RelayFormat != types.RelayFormatOpenAI || info.RelayFormat != state.format ||
		info.RelayMode != relayconstant.RelayModeChatCompletions || info.IsPlayground ||
		info.UserId != state.ownerID || info.TokenId != state.tokenID {
		return errScopedChatBodyIdentity
	}
	lineage, err := scopedChatBodyLineage(c, info.UserId, info.TokenId)
	if err != nil || lineage != state.lineage {
		return errScopedChatBodyIdentity
	}
	actual, ok := info.Request.(*dto.GeneralOpenAIRequest)
	if !ok || actual == nil || info.OriginModelName != state.facts.model || info.IsStream != state.facts.stream {
		return errScopedChatBodyStale
	}
	storage, ok := common.CachedNativeBodyStorage(c)
	if !ok || storage != state.storage || storage.Size() != state.size {
		return errScopedChatBodyStale
	}
	body, err := snapshotScopedChatBody(storage)
	if err != nil || int64(len(body)) != state.size || sha256.Sum256(body) != state.digest {
		return errScopedChatBodyStale
	}
	// The hash is over raw decoded storage, before the projection. Equality
	// checks all concrete DTO fields, including unexported cached content, with
	// no method invocation and no MarshalJSON-based equivalence shortcuts.
	expected, facts, err := decodeScopedChatBodyDTO(body)
	if err != nil || facts != state.facts || !reflect.DeepEqual(actual, expected) {
		return errScopedChatBodyStale
	}
	return nil
}

func scopedChatBodyLineage(c *gin.Context, ownerID, tokenID int) (*textOutputReservationIngressLineage, error) {
	mode, selected, err := PinnedTextOutputReservationIngress(c, types.RelayFormatOpenAI, ownerID, tokenID)
	if err != nil || !selected || mode != "enforce" {
		return nil, errScopedChatBodyIdentity
	}
	if c.Request.URL.Path != "/v1/chat/completions" || c.Request.Context().Err() != nil {
		return nil, errScopedChatBodyIdentity
	}
	contentTypes := c.Request.Header.Values("Content-Type")
	if len(contentTypes) != 1 || len(contentTypes[0]) > 256 {
		return nil, errScopedChatBodyInvalid
	}
	mediaType, _, err := mime.ParseMediaType(contentTypes[0])
	if err != nil || mediaType != "application/json" {
		return nil, errScopedChatBodyInvalid
	}
	// Successful pin verification already checked the paired Gin decision and
	// this nonzero request marker; keep the marker to reject later replacements.
	lineage, ok := c.Request.Context().Value(textOutputReservationIngressContextKey{}).(*textOutputReservationIngressLineage)
	if !ok || lineage == nil {
		return nil, errScopedChatBodyIdentity
	}
	return lineage, nil
}

func snapshotScopedChatBody(storage common.BodyStorage) ([]byte, error) {
	size := storage.Size()
	if size <= 0 || size > MaxScopedTextIngressBytes {
		return nil, errScopedChatBodyInvalid
	}
	reader, err := storage.NewReader()
	if err != nil || reader == nil {
		return nil, errScopedChatBodyInvalid
	}
	defer reader.Close()
	body, err := io.ReadAll(io.LimitReader(reader, size+1))
	if err != nil || int64(len(body)) != size {
		return nil, errScopedChatBodyInvalid
	}
	return body, nil
}

// decodeScopedChatBodyDTO is only called after the exact bytes have passed the
// raw shape scanner (or matched their stored digest). The standard decoder
// targets closed primitives here, never dto.Request, user-defined methods or
// GetTokenCountMeta. Constructing the expected concrete request explicitly also
// makes new DTO fields fail closed on comparison unless included later by review.
func decodeScopedChatBodyDTO(body []byte) (*dto.GeneralOpenAIRequest, scopedChatBodyFacts, error) {
	var raw struct {
		Model               string          `json:"model"`
		MaxTokens           *uint           `json:"max_tokens"`
		MaxCompletionTokens *uint           `json:"max_completion_tokens"`
		Stream              *bool           `json:"stream"`
		Store               json.RawMessage `json:"store"`
		StreamOptions       *struct {
			IncludeUsage bool `json:"include_usage"`
		} `json:"stream_options"`
		Messages []struct {
			Role    string  `json:"role"`
			Content any     `json:"content"`
			Name    *string `json:"name"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &raw) != nil || (raw.MaxTokens == nil) == (raw.MaxCompletionTokens == nil) {
		return nil, scopedChatBodyFacts{}, errScopedChatBodyInvalid
	}
	facts := scopedChatBodyFacts{model: raw.Model, stream: raw.Stream != nil && *raw.Stream}
	if facts.completion = raw.MaxCompletionTokens != nil; facts.completion {
		facts.outputCap = *raw.MaxCompletionTokens
	} else {
		facts.outputCap = *raw.MaxTokens
	}
	if facts.outputCap == 0 || uint64(facts.outputCap) > uint64(common.MaxRequestTokens) {
		return nil, scopedChatBodyFacts{}, errScopedChatBodyInvalid
	}
	request := &dto.GeneralOpenAIRequest{
		Model: raw.Model, MaxTokens: raw.MaxTokens, MaxCompletionTokens: raw.MaxCompletionTokens,
		Stream: raw.Stream, Store: raw.Store, Messages: make([]dto.Message, len(raw.Messages)),
	}
	if raw.StreamOptions != nil {
		request.StreamOptions = &dto.StreamOptions{IncludeUsage: raw.StreamOptions.IncludeUsage}
	}
	for i, message := range raw.Messages {
		request.Messages[i] = dto.Message{Role: message.Role, Content: message.Content, Name: message.Name}
	}
	return request, facts, nil
}
