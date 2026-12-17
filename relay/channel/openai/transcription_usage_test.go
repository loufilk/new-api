package openai

import (
	"bytes"
	"encoding/binary"
	"errors"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/require"
)

// Observe the real shared calculation at its settlement boundary without
// modifying a ledger or simulating a real strict/speed storage backend.
type transcriptionQuotaProbe struct {
	relaycommon.BillingSettler
	quota, calls int
}

func (p *transcriptionQuotaProbe) GetPreConsumedQuota() int { return 0 }
func (p *transcriptionQuotaProbe) Settle(quota int) error {
	p.quota = quota
	p.calls++
	return errors.New("test stops before emitting a ledger/statistics record")
}

func TestTranscriptionAudioQuotaUsesCompleteTextOutput(t *testing.T) {
	oldLog := common.LogConsumeEnabled
	common.LogConsumeEnabled = false
	oldCompletion := ratio_setting.CompletionRatio2JSONString()
	oldAudio := ratio_setting.AudioRatio2JSONString()
	t.Cleanup(func() {
		common.LogConsumeEnabled = oldLog
		require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(oldCompletion))
		require.NoError(t, ratio_setting.UpdateAudioRatioByJSONString(oldAudio))
	})
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{"stt/quota-fixture":4}`))
	require.NoError(t, ratio_setting.UpdateAudioRatioByJSONString(`{"stt/quota-fixture":5}`))
	for _, mode := range []string{common.BillingModeStrict, common.BillingModeSpeedFirst} {
		t.Run(mode, func(t *testing.T) {
			// Both the official complete split and a compatible audio-only
			// split account for the same 14 input and 31 output tokens.
			for _, details := range []string{`"audio_tokens":4,"text_tokens":10`, `"audio_tokens":4`} {
				reply := `data: {"type":"transcript.text.done","text":"bonjour","usage":{"type":"tokens","input_tokens":14,"input_token_details":{` + details + `},"output_tokens":31,"total_tokens":45}}` + "\n\n"
				c, _, info, resp := responsesStreamFixture(t, strings.NewReader(reply))
				ctx, err := common.PinRequestBillingMode(c.Request.Context(), common.RequestBillingModeSnapshot{Mode: mode})
				require.NoError(t, err)
				c.Request = c.Request.WithContext(ctx)
				c.Set(audioTranscriptionStreamKey, true)
				info.RelayMode = relayconstant.RelayModeAudioTranscription
				info.IsStream = false
				info.OriginModelName = "stt/quota-fixture"
				info.PriceData.ModelRatio = 3
				info.PriceData.GroupRatioInfo.GroupRatio = 2
				probe := &transcriptionQuotaProbe{}
				info.Billing = probe
				problem, usage := OpenaiSTTHandler(c, resp, info, "json")
				require.Nil(t, problem)
				require.Equal(t, 4, usage.PromptTokensDetails.AudioTokens)
				require.Equal(t, 10, usage.PromptTokensDetails.TextTokens)
				require.Equal(t, 31, usage.CompletionTokenDetails.TextTokens)
				require.Equal(t, 45, usage.TotalTokens)
				// AudioHelper routes usage with nonzero audio input to this
				// path, so output must contribute at the text completion price.
				service.PostAudioConsumeQuota(c, info, usage, nil)
				require.Equal(t, 1, probe.calls)
				require.Equal(t, (10+31*4+4*5)*3*2, probe.quota)
			}
		})
	}
}

func TestTranscriptionExplicitReceiptDoesNotFallbackToUpload(t *testing.T) {
	wav := make([]byte, 44+48000)
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:8], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:20], 16)
	binary.LittleEndian.PutUint16(wav[20:22], 1)
	binary.LittleEndian.PutUint16(wav[22:24], 1)
	binary.LittleEndian.PutUint32(wav[24:28], 24000)
	binary.LittleEndian.PutUint32(wav[28:32], 48000)
	binary.LittleEndian.PutUint16(wav[32:34], 2)
	binary.LittleEndian.PutUint16(wav[34:36], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:44], 48000)
	var formBody bytes.Buffer
	writer := multipart.NewWriter(&formBody)
	file, err := writer.CreateFormFile("file", "silence.wav")
	require.NoError(t, err)
	_, err = file.Write(wav)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	form, err := multipart.NewReader(&formBody, writer.Boundary()).ReadForm(1 << 20)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, form.RemoveAll()) })
	for _, tc := range []struct {
		name, usage            string
		estimate, zero, review bool
	}{
		{"absent", "", true, false, false},
		{"confirmed zero tokens", `,"usage":{"type":"tokens","input_tokens":0,"output_tokens":0,"total_tokens":0}`, false, true, false},
		{"confirmed zero seconds", `,"usage":{"type":"duration","seconds":0}`, false, true, false},
		{"explicit unknown", `,"usage":null`, false, false, true},
		{"incomplete receipt", `,"usage":{"type":"tokens","total_tokens":9}`, false, false, true},
		{"unsupported modality", `,"usage":{"type":"tokens","input_tokens":3,"output_tokens":6,"output_tokens_details":{"audio_tokens":2}}`, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w, info, resp := responsesStreamFixture(t, strings.NewReader(`{"text":"bonjour"`+tc.usage+`}`))
			resp.Header.Set("Content-Type", "application/json")
			c.Set(audioUploadKey, form.File["file"][0])
			problem, usage := OpenaiSTTHandler(c, resp, info, "json")
			require.Nil(t, problem)
			require.NotEmpty(t, w.Body.String())
			require.Equal(t, tc.estimate, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
			require.Equal(t, tc.review, common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete))
			require.Equal(t, tc.zero, ConfirmedZeroTranscriptionUsage(c))
			if tc.estimate {
				require.Equal(t, 17, usage.TotalTokens)
			}
			if tc.zero {
				require.Zero(t, usage.TotalTokens)
			}
		})
	}
}

func TestConfirmedTranscriptUsesFixedOrTieredRequestPriceWithZeroTokens(t *testing.T) {
	was := common.LogConsumeEnabled
	common.LogConsumeEnabled = false
	t.Cleanup(func() { common.LogConsumeEnabled = was })
	for _, tc := range []struct {
		name, expression             string
		usePrice, receipt, delivered bool
		quota                        int
	}{
		{"flat fixed with no usage", "", true, false, true, 100},
		{"flat fixed with zero usage", "", true, true, true, 100},
		{"tiered fixed with zero usage", `tier("request", fixed(0.01))`, false, true, true, 10000},
		{"tiered metered with zero usage", `tier("tokens", p*2+c*3)`, false, true, true, 0},
		{"flat metered with zero usage", "", false, true, true, 0},
		{"flat fixed without delivery", "", true, true, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := `{"text":"bonjour"}`
			if tc.receipt {
				reply = `{"text":"bonjour","usage":{"type":"tokens","input_tokens":0,"output_tokens":0,"total_tokens":0}}`
			}
			c, w, info, resp := responsesStreamFixture(t, strings.NewReader(reply))
			resp.Header.Set("Content-Type", "application/json")
			if !tc.delivered {
				resp.Header.Set("Content-Type", "application/xml")
			}
			info.PriceData.UsePrice = tc.usePrice
			info.PriceData.ModelPrice = 50 / common.QuotaPerUnit
			info.PriceData.ModelRatio = 1
			info.PriceData.GroupRatioInfo.GroupRatio = 2
			info.OriginModelName = "transcription-fixed-fixture"
			if tc.expression != "" {
				info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{
					BillingMode: "tiered_expr", ExprString: tc.expression, ExprHash: billingexpr.ExprHashString(tc.expression),
					GroupRatio: 2, QuotaPerUnit: 500000,
				}
			}
			probe := &transcriptionQuotaProbe{}
			info.Billing = probe
			problem, usage := OpenaiSTTHandler(c, resp, info, "json")
			if !tc.delivered {
				require.NotNil(t, problem)
				require.False(t, info.BillingOutputObserved)
				require.False(t, c.Writer.Written())
				require.Zero(t, probe.calls)
				return
			}
			require.Nil(t, problem)
			require.Equal(t, http.StatusOK, w.Code)
			require.True(t, info.BillingOutputObserved)
			require.Zero(t, usage.TotalTokens)
			// Inspect the existing price path, stopping just before ledger IO.
			service.PostTextConsumeQuota(c, info, usage, nil)
			require.Equal(t, 1, probe.calls)
			require.Equal(t, tc.quota, probe.quota)
		})
	}
}
