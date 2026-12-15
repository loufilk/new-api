package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	openaichannel "github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type emptyPolicyAdaptor struct {
	openaichannel.Adaptor
	payload string
}

func emptyPolicyResponse(payload string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(payload))}
}

func (a *emptyPolicyAdaptor) DoRequest(_ *gin.Context, _ *relaycommon.RelayInfo, _ io.Reader) (any, error) {
	return emptyPolicyResponse(a.payload), nil
}

func emptyPolicySetup(t *testing.T) {
	t.Helper()
	require.NoError(t, i18n.Init())
	prev := constant.StreamingTimeout
	constant.StreamingTimeout = 10
	t.Cleanup(func() { constant.StreamingTimeout = prev })
}

func emptyPolicyContext(t *testing.T, format types.RelayFormat, stream bool) (*gin.Context, *relaycommon.RelayInfo, *httptest.ResponseRecorder, *recordedSettlement) {
	t.Helper()
	path := "/v1/chat/completions"
	if format == types.RelayFormatClaude {
		path = "/v1/messages"
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	ctx, err := common.PinRequestBillingMode(t.Context(), common.RequestBillingModeSnapshot{Mode: common.BillingModeStrict})
	require.NoError(t, err)
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, path, nil)
	billing := &recordedSettlement{}
	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeChatCompletions, RelayFormat: format, OriginModelName: "gpt-4o", StartTime: time.Now(), RequestURLPath: path,
		IsStream: stream, DisablePing: true, ShouldIncludeUsage: true, Billing: billing,
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, UpstreamModelName: "gpt-4o"},
	}
	info.ChannelSetting.NoChargeEmptyFailure = true
	info.SetEstimatePromptTokens(100)
	return c, info, w, billing
}

func emptyPolicyConverted(c *gin.Context, info *relaycommon.RelayInfo, payload string) (*dto.Usage, *types.NewAPIError) {
	adaptor := &emptyPolicyAdaptor{payload: payload}
	adaptor.Init(info)
	return relayResponsesRequest(c, info, adaptor, &dto.OpenAIResponsesRequest{Model: "gpt-4o", Input: []byte(`"hello"`)}, true)
}

func TestEmptyPolicyConvertedResponses(t *testing.T) {
	emptyPolicySetup(t)
	for _, format := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatClaude} {
		for _, stream := range []bool{true, false} {
			for _, payload := range []string{"", "data: [DONE]\n\n"} {
				name := string(format)
				if stream {
					name += "/stream"
				} else {
					name += "/buffered"
				}
				if payload == "" {
					name += "/eof"
				} else {
					name += "/done"
				}
				t.Run(name, func(t *testing.T) {
					c, info, w, billing := emptyPolicyContext(t, format, stream)
					usage, apiErr := emptyPolicyConverted(c, info, payload)
					require.Nil(t, usage)
					require.NotNil(t, apiErr)
					require.Equal(t, types.ErrorCodeEmptyResponse, apiErr.GetErrorCode())
					require.True(t, info.StreamStatus.EndedWithoutEvent())
					require.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection))
					require.Empty(t, w.Body.String(), "the outer relay owns the one terminal error")
					consumePartialTextStreamQuota(c, info, usage)
					require.NotNil(t, RefundFailedRequestBilling(c, info, apiErr))
					require.False(t, RequestBillingDeliveryUnknown(c))
					require.True(t, billing.refunded)
					require.Empty(t, billing.settled)
				})
			}
		}
	}
}

func TestEmptyPolicyConvertedDataIsNotAnEmptyEOF(t *testing.T) {
	emptyPolicySetup(t)
	for _, clientStream := range []bool{false, true} {
		c, info, _, _ := emptyPolicyContext(t, types.RelayFormatOpenAI, clientStream)
		_, apiErr := emptyPolicyConverted(c, info, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_x\",\"model\":\"gpt-4o\"}}\n\n")
		require.NotNil(t, apiErr)
		require.NotEqual(t, types.ErrorCodeEmptyResponse, apiErr.GetErrorCode())
		require.False(t, info.StreamStatus.EndedWithoutEvent())
		require.False(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection))
	}
}

func TestEmptyPolicyNativeDoneHasNoSyntheticSuccess(t *testing.T) {
	emptyPolicySetup(t)
	for _, pending := range []bool{false, true} {
		c, info, w, billing := emptyPolicyContext(t, types.RelayFormatOpenAI, true)
		common.SetContextKey(c, constant.ContextKeyUpstreamSubmissionPending, pending)
		usage, apiErr := openaichannel.OaiStreamHandler(c, info, emptyPolicyResponse("data: [DONE]\n\n"))
		require.NotNil(t, apiErr)
		require.Nil(t, usage)
		require.Empty(t, w.Body.String(), "no success [DONE], usage frame or duplicate error")
		require.Equal(t, !pending, common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection))
		consumePartialTextStreamQuota(c, info, usage)
		final := RefundFailedRequestBilling(c, info, apiErr)
		require.NotNil(t, final)
		require.Equal(t, pending, RequestBillingDeliveryUnknown(c))
		require.Equal(t, !pending, billing.refunded)
		require.Empty(t, billing.settled)
		if pending {
			require.True(t, types.IsSkipRetryError(final))
		} else {
			require.Equal(t, types.ErrorCodeEmptyResponse, final.GetErrorCode())
		}
	}
}

func TestEmptyPolicyProviderSourceNotConvertedOutput(t *testing.T) {
	emptyPolicySetup(t)
	const source = `export const meta = {apiVersion:1,key:"billing-empty",name:"Billing empty",version:"1.0.0",author:{name:"Test"},relay:[{incoming_path:"/v1/chat/completions",upstream_path:"/jobs",converter:"plugin"}]};
export function convertRequest() {return {body:{prompt:"work"},stream:true}}
export function convertResponse() {return {body:{}}}
export function convertStreamEvent(ctx,event) {return {events:[]}}`
	for _, tc := range []struct {
		name, payload                          string
		dropped, synthetic, accepted, disabled bool
	}{
		{name: "raw EOF"},
		{name: "source event dropped by plugin", payload: "data: {\"text\":\"work\"}\n\n", dropped: true},
		{name: "EOF hook manufactures a successful terminal", synthetic: true},
		{name: "accepted job has no next poll", synthetic: true, accepted: true},
		{name: "disabled keeps the converted response", synthetic: true, disabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := source
			if tc.synthetic {
				script = strings.Replace(source, "events:[]", `events:event.done ? [{data:JSON.stringify({choices:[],usage:{prompt_tokens:90,completion_tokens:0,total_tokens:90}})},{data:"[DONE]"}] : []`, 1)
			}
			unknown := tc.dropped || tc.accepted
			c, info, adaptor, billing := newProviderBillingContext(t, script, "https://provider.invalid", true)
			info.ChannelSetting.NoChargeEmptyFailure = !tc.disabled
			service.InitHttpClient()
			client, err := service.GetHttpClientWithProxySettings("", info.ChannelSetting)
			require.NoError(t, err)
			old := client.Transport
			t.Cleanup(func() { client.Transport = old })
			client.Transport = providerBillingTransport(func(r *http.Request) (*http.Response, error) {
				response := emptyPolicyResponse(tc.payload)
				response.Request = r
				if tc.accepted {
					response.StatusCode = http.StatusAccepted
				}
				return response, nil
			})
			raw, err := adaptor.DoRequest(c, info, strings.NewReader(`{"model":"m"}`))
			require.NoError(t, err)
			require.Equal(t, tc.dropped, c.GetBool(helper.EmptyStreamUnconfirmedKey))
			require.Equal(t, tc.accepted, common.GetContextKeyBool(c, constant.ContextKeyUpstreamSubmissionPending))
			resp := raw.(*http.Response)
			if tc.disabled {
				wire, readErr := io.ReadAll(resp.Body)
				require.NoError(t, readErr)
				require.NoError(t, resp.Body.Close())
				require.Contains(t, string(wire), "prompt_tokens")
				require.Contains(t, string(wire), "[DONE]")
				return
			}
			usage, apiErr := adaptor.DoResponse(c, resp, info)
			require.True(t, info.StreamStatus.EndedWithoutEvent())
			require.False(t, c.Writer.Written())
			if empty := WaiveEmptyStreamFailure(c, info); empty != nil {
				apiErr = empty
			}
			require.NotNil(t, apiErr)
			require.Equal(t, !unknown, common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection))
			consumePartialTextStreamQuota(c, info, usage)
			final := RefundFailedRequestBilling(c, info, apiErr)
			require.NotNil(t, final)
			require.Equal(t, unknown, RequestBillingDeliveryUnknown(c))
			require.Equal(t, !unknown, billing.refunded)
			require.Empty(t, billing.settled)
			if unknown {
				require.True(t, types.IsSkipRetryError(final))
			}
		})
	}
}
