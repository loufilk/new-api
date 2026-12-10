package relay

import (
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSingleAttemptHTTPRelayHandlers(t *testing.T) {
	// Record the production settlement callback without a database. The fixtures
	// deliberately report no billable usage and do not enqueue usage counters.
	logConsume := common.LogConsumeEnabled
	global := model_setting.GetGlobalSettings()
	passThrough := global.PassThroughRequestEnabled
	common.LogConsumeEnabled = false
	global.PassThroughRequestEnabled = false
	t.Cleanup(func() {
		common.LogConsumeEnabled = logConsume
		global.PassThroughRequestEnabled = passThrough
	})

	const (
		maxFixtureBody = 4 << 10
		clientModel    = "fixture-client-model"
		wireModel      = "fixture-upstream-model"
		audioBytes     = "synthetic fixture audio bytes"
		embeddingInput = `{"model":"fixture-client-model","input":["fixture input"],"dimensions":2}`
		rerankInput    = `{ "model":"fixture-client-model", "query":"fixture query", "documents":["fixture doc"], "vendor_fixture":false }`
		audioReply     = `{"text":"fixture transcript"}`
		embeddingReply = `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.25]}],"usage":{"prompt_tokens":0,"total_tokens":0}}`
		rerankReply    = `{"results":[{"index":0,"relevance_score":0.25}],"usage":{"total_tokens":0}}`
	)
	var audio bytes.Buffer
	multipartWriter := multipart.NewWriter(&audio)
	require.NoError(t, multipartWriter.WriteField("model", clientModel))
	require.NoError(t, multipartWriter.WriteField("response_format", "json"))
	audioPart, err := multipartWriter.CreateFormFile("file", "fixture.wav")
	require.NoError(t, err)
	_, err = io.WriteString(audioPart, audioBytes)
	require.NoError(t, err)
	require.NoError(t, multipartWriter.Close())

	type observedRequest struct {
		method, path, mediaType, body string
		contentLength                 int64
	}
	checkAudio := func(t *testing.T, hit observedRequest) {
		t.Helper()
		mediaType, params, err := mime.ParseMediaType(hit.mediaType)
		require.NoError(t, err)
		require.Equal(t, "multipart/form-data", mediaType)
		form, err := multipart.NewReader(strings.NewReader(hit.body), params["boundary"]).ReadForm(1 << 16)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, form.RemoveAll()) })
		require.Equal(t, []string{wireModel}, form.Value["model"])
		require.Equal(t, []string{"json"}, form.Value["response_format"])
		require.Len(t, form.File["file"], 1)
		file, err := form.File["file"][0].Open()
		require.NoError(t, err)
		defer file.Close()
		contents, err := io.ReadAll(file)
		require.NoError(t, err)
		require.Equal(t, audioBytes, string(contents))
	}
	type route struct {
		name, path, body, contentType, reply string
		newRequest                           func() dto.Request
		mode                                 int
		format                               types.RelayFormat
		run                                  func(*gin.Context, *relaycommon.RelayInfo) *types.NewAPIError
		raw                                  bool
		mappedStatus, wrongTypeStatus        int
	}
	for _, r := range []route{
		{name: "audio", path: "/v1/audio/transcriptions", body: audio.String(), contentType: multipartWriter.FormDataContentType(),
			reply: audioReply, newRequest: func() dto.Request { return &dto.AudioRequest{Model: clientModel, ResponseFormat: "json"} },
			mode: relayconstant.RelayModeAudioTranscription, format: types.RelayFormatOpenAIAudio, run: AudioHelper,
			mappedStatus: http.StatusConflict, wrongTypeStatus: http.StatusInternalServerError},
		{name: "embedding", path: "/v1/embeddings", body: embeddingInput, contentType: "application/json",
			reply: embeddingReply, newRequest: func() dto.Request { return &dto.EmbeddingRequest{} }, mode: relayconstant.RelayModeEmbeddings,
			format: types.RelayFormatEmbedding, run: EmbeddingHelper, mappedStatus: http.StatusOK, wrongTypeStatus: http.StatusBadRequest},
		{name: "rerank converted", path: "/v1/rerank", body: rerankInput, contentType: "application/json",
			reply: rerankReply, newRequest: func() dto.Request { return &dto.RerankRequest{} }, mode: relayconstant.RelayModeRerank,
			format: types.RelayFormatRerank, run: RerankHelper, mappedStatus: http.StatusConflict, wrongTypeStatus: http.StatusBadRequest},
		{name: "rerank raw", path: "/v1/rerank", body: rerankInput, contentType: "application/json",
			reply: rerankReply, newRequest: func() dto.Request { return &dto.RerankRequest{} }, mode: relayconstant.RelayModeRerank, format: types.RelayFormatRerank,
			run: RerankHelper, raw: true, mappedStatus: http.StatusConflict, wrongTypeStatus: http.StatusBadRequest},
	} {
		for _, outcome := range []string{"accepted", "redirect rejected", "cancel before send", "cancel after send", "wrong request type"} {
			t.Run(r.name+"/"+outcome, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, r.path, strings.NewReader(r.body)).WithContext(ctx)
				c.Request.Header.Set("Content-Type", r.contentType)
				cleaned := false
				t.Cleanup(func() {
					if !cleaned {
						common.CleanupBodyStorage(c)
					}
					if c.Request.MultipartForm != nil {
						require.NoError(t, c.Request.MultipartForm.RemoveAll())
					}
				})

				var mu sync.Mutex
				var hits []observedRequest
				upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					// Count even a second handler whose body never finishes.
					mu.Lock()
					attempt := len(hits)
					hits = append(hits, observedRequest{
						method: req.Method, path: req.URL.Path, mediaType: req.Header.Get("Content-Type"),
						contentLength: req.ContentLength,
					})
					mu.Unlock()

					body, err := io.ReadAll(io.LimitReader(req.Body, maxFixtureBody+1))
					if err != nil {
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					if len(body) > maxFixtureBody {
						w.WriteHeader(http.StatusRequestEntityTooLarge)
						return
					}
					mu.Lock()
					hits[attempt].body = string(body)
					mu.Unlock()

					if outcome == "cancel after send" {
						cancel()
						select {
						case <-req.Context().Done():
						case <-time.After(2 * time.Second):
							w.WriteHeader(http.StatusGatewayTimeout)
						}
						return
					}
					w.Header().Set("Content-Type", "application/json")
					if outcome == "redirect rejected" {
						// The two snapshots differ by design: only the real dispatch may
						// publish the late value. Gin Get/Set serialize map access.
						c.Set("status_code_mapping", `{"307":409}`)
						w.Header().Set("Location", "/unexpected-second-attempt")
						w.WriteHeader(http.StatusTemporaryRedirect)
						_, _ = io.WriteString(w, `{"error":{"type":"fixture_rejection","code":"fixture_rejection","message":"synthetic upstream rejection"}}`)
						return
					}
					_, _ = io.WriteString(w, r.reply)
				}))
				upstream.Config.ReadHeaderTimeout = time.Second
				upstream.Config.ReadTimeout = 2 * time.Second
				upstream.Config.WriteTimeout = 3 * time.Second
				upstream.Config.IdleTimeout = time.Second
				upstream.Start()

				var closeOnce sync.Once
				var drained bool
				drain := func() bool {
					closeOnce.Do(func() {
						done := make(chan struct{})
						// Close stops accepting and joins owned handlers. Never wait
						// while holding mu, which those handlers need to finish.
						go func() {
							defer close(done)
							upstream.Close()
						}()
						timer := time.NewTimer(4 * time.Second)
						defer timer.Stop()
						select {
						case <-done:
							drained = true
						case <-timer.C:
							cancel()
						}
					})
					return drained
				}
				t.Cleanup(func() {
					if !drain() {
						t.Error("fixture listener or handler did not drain within the deadline")
					}
				})
				common.SetContextKey(c, constant.ContextKeyOriginalModel, clientModel)
				common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
				common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
				common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: r.raw})
				c.Set("model_mapping", `{"fixture-client-model":"fixture-upstream-model"}`)
				// A 307 mapped to 200 is still an error, not a response or settlement.
				c.Set("status_code_mapping", `{"307":200}`)

				req := r.newRequest()
				if r.mode != relayconstant.RelayModeAudioTranscription {
					require.NoError(t, common.UnmarshalJsonStr(r.body, req))
				}
				if outcome == "wrong request type" {
					req = &dto.GeneralOpenAIRequest{Model: clientModel}
				}
				before, err := common.Marshal(req)
				require.NoError(t, err)
				settlement := &recordedSettlement{}
				info := &relaycommon.RelayInfo{Request: req, OriginModelName: clientModel, RequestURLPath: r.path,
					RelayMode: r.mode, RelayFormat: r.format, StartTime: time.Now(), Billing: settlement}
				info.UserSetting.QuotaWarningEnabled = new(bool)

				var borrowed common.BodyStorage
				if r.raw {
					borrowed, err = common.GetBodyStorage(c)
					require.NoError(t, err)
				}
				if outcome == "cancel before send" {
					cancel()
				}
				apiErr := r.run(c, info)
				after, err := common.Marshal(req)
				require.NoError(t, err)
				require.Equal(t, before, after, "the admitted request remains unchanged")

				require.True(t, drain(), "don't count calls until the listener is closed and handlers have drained")
				mu.Lock()
				observed := append([]observedRequest(nil), hits...)
				mu.Unlock()
				switch outcome {
				case "accepted":
					require.Nil(t, apiErr)
					require.Equal(t, http.StatusOK, rec.Code)
					if r.mode == relayconstant.RelayModeRerank {
						var got, want dto.RerankResponse
						require.NoError(t, common.UnmarshalJsonStr(rec.Body.String(), &got))
						require.NoError(t, common.UnmarshalJsonStr(r.reply, &want))
						require.Equal(t, want.Results, got.Results)
					} else {
						require.JSONEq(t, r.reply, rec.Body.String())
					}
					require.Equal(t, []int{0}, settlement.settled)
				case "redirect rejected":
					require.NotNil(t, apiErr)
					require.Equal(t, types.ErrorTypeOpenAIError, apiErr.GetErrorType())
					require.Equal(t, types.ErrorCode("fixture_rejection"), apiErr.GetErrorCode())
					require.Equal(t, r.mappedStatus, apiErr.StatusCode)
					require.EqualError(t, apiErr, "synthetic upstream rejection")
				case "cancel before send", "cancel after send":
					require.NotNil(t, apiErr)
					require.Equal(t, service.ClientGoneErrorCode, apiErr.GetErrorCode())
					require.Equal(t, service.StatusClientClosedRequest, apiErr.StatusCode)
					require.True(t, types.IsSkipRetryError(apiErr))
				case "wrong request type":
					require.NotNil(t, apiErr)
					require.Equal(t, types.ErrorCodeInvalidRequest, apiErr.GetErrorCode())
					require.Equal(t, r.wrongTypeStatus, apiErr.StatusCode)
					require.True(t, types.IsSkipRetryError(apiErr))
				}
				if outcome != "accepted" {
					require.Empty(t, settlement.settled)
					require.Empty(t, rec.Body.String())
				}
				require.False(t, settlement.refunded)
				if outcome == "cancel before send" || outcome == "wrong request type" {
					require.Empty(t, observed)
				} else {
					require.Len(t, observed, 1, "one wire attempt; never follow the fixture redirect")
					require.Equal(t, http.MethodPost, observed[0].method)
					require.Equal(t, r.path, observed[0].path)
					require.Equal(t, int64(len(observed[0].body)), observed[0].contentLength)
					switch {
					case r.raw:
						require.Equal(t, r.body, observed[0].body)
					case r.mode == relayconstant.RelayModeAudioTranscription:
						checkAudio(t, observed[0])
					case r.mode == relayconstant.RelayModeEmbeddings:
						require.JSONEq(t, `{"model":"fixture-upstream-model","input":["fixture input"],"dimensions":2}`, observed[0].body)
					default:
						require.JSONEq(t, `{"model":"fixture-upstream-model","query":"fixture query","documents":["fixture doc"]}`, observed[0].body)
					}
				}
				if borrowed != nil {
					data, err := borrowed.Bytes()
					require.NoError(t, err, "the helper does not close middleware-owned raw storage")
					require.Equal(t, r.body, string(data))
					common.CleanupBodyStorage(c)
					cleaned = true
					_, err = borrowed.Bytes()
					require.ErrorIs(t, err, common.ErrStorageClosed)
				}
			})
		}
	}
}
