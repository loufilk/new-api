package relay

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type relayBodyCase struct {
	name, path    string
	format        types.RelayFormat
	channel, mode int
	run           func(*gin.Context, *relaycommon.RelayInfo) *types.NewAPIError
}

var relayBodyCases = []relayBodyCase{
	{"Messages", "/v1/messages", types.RelayFormatClaude, constant.ChannelTypeAnthropic, relayconstant.RelayModeChatCompletions, ClaudeHelper},
	{"Chat", "/v1/chat/completions", types.RelayFormatOpenAI, constant.ChannelTypeOpenAI, relayconstant.RelayModeChatCompletions, TextHelper},
	{"Responses", "/v1/responses", types.RelayFormatOpenAIResponses, constant.ChannelTypeOpenAI, relayconstant.RelayModeResponses, ResponsesHelper},
}

func (route relayBodyCase) request(tb testing.TB, body []byte) dto.Request {
	tb.Helper()
	var req dto.Request
	switch route.format {
	case types.RelayFormatClaude:
		req = &dto.ClaudeRequest{}
	case types.RelayFormatOpenAI:
		req = &dto.GeneralOpenAIRequest{}
	case types.RelayFormatOpenAIResponses:
		req = &dto.OpenAIResponsesRequest{}
	}
	require.NoError(tb, common.Unmarshal(body, req))
	return req
}

func (route relayBodyCase) prepare(raw []byte, req dto.Request, baseURL string, passthrough bool) (*gin.Context, *relaycommon.RelayInfo) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, route.path, bytes.NewReader(raw))
	c.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "client-model")
	common.SetContextKey(c, constant.ContextKeyChannelType, route.channel)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, baseURL)
	common.SetContextKey(c, constant.ContextKeyChannelKey, "fixture")
	common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: passthrough})
	info := &relaycommon.RelayInfo{OriginModelName: "client-model", RelayFormat: route.format, RelayMode: route.mode, RequestURLPath: route.path, Request: req}
	return c, info
}

// Stop at the wire boundary, before any successful usage or charge.
func rejectBody(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = io.WriteString(w, `{"error":{"type":"invalid_request_error","message":"fixture"}}`)
}

func TestPassThroughKeepsOriginalWhileMappingEachAttempt(t *testing.T) {
	require.NoError(t, i18n.Init())
	service.InitHttpClient()
	for _, route := range relayBodyCases {
		t.Run(route.name, func(t *testing.T) {
			captured := make(chan []byte, 2)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				captured <- raw
				rejectBody(w)
			}))
			defer upstream.Close()
			input := `[{"role":"user","content":"hello"}]`
			field := "messages"
			switch route.format {
			case types.RelayFormatClaude:
				input = `[{"role":"assistant","content":[{"type":"thinking","thinking":"","signature":"opaque"},{"type":"redacted_thinking","data":"preserved"}]},{"role":"user","content":"continue"}]`
			case types.RelayFormatOpenAIResponses:
				field = "input"
			}
			body := []byte(`{ "model":"client-model", "` + field + `":` + input + `,"stream":false,"extension":9007199254740993 }`)
			req := route.request(t, body)
			before, err := common.Marshal(req)
			require.NoError(t, err)
			c, info := route.prepare(body, req, upstream.URL, true)
			defer common.CleanupBodyStorage(c)
			for _, mapped := range []string{"mapped-one", "mapped-two"} {
				c.Set("model_mapping", `{"client-model":"`+mapped+`"}`)
				failure := route.run(c, info)
				require.NotNil(t, failure)
				require.Equal(t, http.StatusBadRequest, failure.StatusCode)
				require.Len(t, captured, 1)
				assert.Equal(t, body, <-captured)
				assert.Equal(t, mapped, info.UpstreamModelName)
				after, err := common.Marshal(req)
				require.NoError(t, err)
				assert.JSONEq(t, string(before), string(after))
			}
		})
	}
}

func BenchmarkLargeRelayBody(b *testing.B) {
	require.NoError(b, i18n.Init())
	service.InitHttpClient()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		rejectBody(w)
	}))
	defer upstream.Close()
	for _, route := range relayBodyCases {
		modes := []bool{true}
		if route.format == types.RelayFormatClaude {
			modes = append(modes, false)
		}
		for _, pass := range modes {
			mode := "PassThrough"
			if !pass {
				mode = "Native"
			}
			b.Run(route.name+"/"+mode, func(b *testing.B) {
				field := "messages"
				if route.format == types.RelayFormatOpenAIResponses {
					field = "input"
				}
				item := `{"role":"user","content":[{"type":"text","text":"` + strings.Repeat("a", 1024) + `"}]}`
				raw := []byte(`{"model":"client-model","max_tokens":128,"` + field + `":[` + strings.Repeat(item+",", 191) + item + `]}`)
				req := route.request(b, raw)
				b.SetBytes(int64(len(raw)))
				b.ReportAllocs()
				for b.Loop() {
					c, info := route.prepare(raw, req, upstream.URL, pass)
					failure := route.run(c, info)
					common.CleanupBodyStorage(c)
					if failure == nil || failure.StatusCode != http.StatusBadRequest {
						b.Fatal("fixture request did not complete")
					}
				}
			})
		}
	}
}

func TestNativeClaudeAttemptsKeepControlHeadersAndSignedHistory(t *testing.T) {
	require.NoError(t, i18n.Init())
	service.InitHttpClient()
	const raw = `{"model":"client-model","max_tokens":1024,"system":"client system","temperature":0,
		"thinking":{"type":"adaptive","display":"omitted","block_binding":{"prefix_mismatch_behavior":"drop_block"}},
		"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"","signature":"opaque"},{"type":"redacted_thinking","data":"unchanged"},{"type":"tool_use","name":"sample","id":"a","input":{"x":false}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"yes"}]}]}`

	for _, channelType := range []int{constant.ChannelTypeAnthropic, constant.ChannelTypeNewAPI, constant.ChannelTypeSub2API} {
		t.Run(constant.GetChannelTypeName(channelType), func(t *testing.T) {
			type sent struct {
				body    []byte
				headers http.Header
			}
			captured := make(chan sent, 2)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				captured <- sent{body, r.Header.Clone()}
				rejectBody(w)
			}))
			defer upstream.Close()
			route := relayBodyCases[0]
			route.channel = channelType
			req := route.request(t, []byte(raw))
			c, info := route.prepare([]byte(raw), req, upstream.URL, false)
			defer common.CleanupBodyStorage(c)
			c.Request.Header.Add("anthropic-beta", "thinking-binding-controls-2026-08-01")
			c.Request.Header.Add("anthropic-beta", "other-fixture")
			c.Request.Header.Set("X-Private-Fixture", "do-not-forward")
			c.Request.Header.Set("Authorization", "Bearer client-fixture")
			for _, prefix := range []string{"first", "second"} {
				wantFeatures := "thinking-binding-controls-2026-08-01,other-fixture"
				if prefix == "second" {
					wantFeatures = "admin-override"
					common.SetContextKey(c, constant.ContextKeyChannelHeaderOverride, map[string]any{"anthropic-beta": wantFeatures})
				}
				common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{SystemPrompt: prefix, SystemPromptOverride: true})
				failure := route.run(c, info)
				require.NotNil(t, failure)
				require.Equal(t, http.StatusBadRequest, failure.StatusCode)
				require.Len(t, captured, 1)
				wire := <-captured
				assert.Equal(t, []string{wantFeatures}, wire.headers.Values("anthropic-beta"))
				assert.Empty(t, wire.headers.Get("X-Private-Fixture"))
				assert.NotContains(t, wire.headers.Get("Authorization"), "client-fixture")
				assert.Equal(t, "fixture", wire.headers.Get("x-api-key"))
				var original, sentFields map[string]common.RawMessage
				require.NoError(t, common.UnmarshalJsonStr(raw, &original))
				require.NoError(t, common.Unmarshal(wire.body, &sentFields))
				for _, key := range []string{"messages", "temperature", "thinking"} {
					assert.JSONEq(t, string(original[key]), string(sentFields[key]), key)
				}
				var system string
				require.NoError(t, common.Unmarshal(sentFields["system"], &system))
				assert.Equal(t, prefix+"\nclient system", system)
				assert.Equal(t, "client system", req.(*dto.ClaudeRequest).System)
			}
		})
	}
}
