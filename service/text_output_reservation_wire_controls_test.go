package service

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const scopedReservationPlainWire = `{"model":"gpt-4","messages":[{"role":"user","content":"literal extra_body and functions are ordinary text"}],"max_tokens":200}`

func scopedReservationWireRequest(t *testing.T, body string) *http.Request {
	t.Helper()
	// No client or transport is invoked by this fixture.
	req, err := http.NewRequest(http.MethodPost, "http://127.0.0.1/mock", strings.NewReader(body))
	require.NoError(t, err)
	return req
}

func TestScopedTextOutputReservationRejectsSurvivingWireControls(t *testing.T) {
	scopedReservationConfigFixture(t, "7:chat")
	outputReservationTestMode(t, "off")
	for _, tc := range []struct{ key, value string }{
		{"functions", `[{"name":"synthetic"}]`},
		{"function_call", `{"name":"synthetic"}`},
		{"search_parameters", `{"mode":"on"}`},
		{"enable_search", `true`},
		{"search_options", `{"forced_search":true}`},
		{"extra_body", `{"vendor":{"fee":"synthetic-marker"}}`},
	} {
		t.Run(tc.key, func(t *testing.T) {
			body := strings.TrimSuffix(scopedReservationPlainWire, "}") + `,"` + tc.key + `":` + tc.value + "}"
			var request dto.GeneralOpenAIRequest
			require.NoError(t, common.Unmarshal([]byte(body), &request))
			wire, err := common.Marshal(&request)
			require.NoError(t, err)
			var fields map[string]common.RawMessage
			require.NoError(t, common.Unmarshal(wire, &fields))
			require.Contains(t, fields, tc.key, "native compatible DTO must reproduce the control")
			scopedReservationRequestFixture(t, 7, 7, func(c *gin.Context, info *relaycommon.RelayInfo) {
				info.Request = &request
				require.Nil(t, PrepareTextOutputReservation(c, info, request.GetTokenCountMeta()))
				hold := &outputReservationStub{held: info.PriceData.QuotaToPreConsume}
				info.Billing = hold
				req := scopedReservationWireRequest(t, string(wire))
				apiErr := ValidateTextOutputReservationHTTP(c, req, info)
				require.NotNil(t, apiErr)
				require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
				require.Equal(t, "output_reservation_unsupported", string(apiErr.GetErrorCode()))
				require.Equal(t, "unsupported_payload", info.OutputReservation.Status)
				require.Zero(t, hold.calls, "reject before growing the original reservation")
				require.NotContains(t, apiErr.Error(), "synthetic")
				got, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				require.Equal(t, wire, got, "do not rewrite or consume the outbound body")
			})
		})
	}
}

func TestScopedTextOutputReservationWireGuardRemainsOnSelectedRequest(t *testing.T) {
	scopedReservationConfigFixture(t, "7:chat")
	outputReservationTestMode(t, "off")
	scopedReservationRequestFixture(t, 7, 7, func(c *gin.Context, info *relaycommon.RelayInfo) {
		require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
		hold := &outputReservationStub{held: 20}
		info.Billing = hold
		require.Nil(t, ValidateTextOutputReservationHTTP(c, scopedReservationWireRequest(t, scopedReservationPlainWire), info))
		require.Equal(t, 200, hold.held)
		require.Equal(t, 1, hold.calls)
		// Raw pass-through/overrides can use different key casing or duplicate
		// fields. Reject by presence even if a later occurrence is null/false.
		for _, tail := range []string{
			`,"ExTrA_BoDy":null`,
			`,"functions":[]`,
			`,"enable_search":true,"enable_search":false`,
			`,"\u0066unction_call":null`,
			`,"\u017fearch_parameters":{"mode":"on"}`, // The Go JSON field fold accepts long S.
		} {
			info.RetryIndex++
			body := strings.TrimSuffix(scopedReservationPlainWire, "}") + tail + "}"
			apiErr := ValidateTextOutputReservationHTTP(c, scopedReservationWireRequest(t, body), info)
			require.NotNil(t, apiErr)
			require.Equal(t, "unsupported_payload", info.OutputReservation.Status)
			require.Equal(t, 1, hold.calls)
		}
	})
}

func TestScopedTextOutputReservationWireGuardLeavesObservationAndUnselectedUnchanged(t *testing.T) {
	scopedReservationConfigFixture(t, "7:chat")
	for _, tc := range []struct {
		name, mode string
		caller     int
		wantCalls  int
	}{
		{"unselected", "off", 8, 0},
		{"global observe", "observe", 7, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outputReservationTestMode(t, tc.mode)
			scopedReservationRequestFixture(t, tc.caller, tc.caller, func(c *gin.Context, info *relaycommon.RelayInfo) {
				require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
				hold := &outputReservationStub{held: 20}
				info.Billing = hold
				body := strings.TrimSuffix(scopedReservationPlainWire, "}") + `,"extra_body":{"legacy":true}}`
				require.Nil(t, ValidateTextOutputReservationHTTP(c, scopedReservationWireRequest(t, body), info))
				require.Equal(t, tc.wantCalls, hold.calls)
			})
		})
	}
}

func TestScopedTextOutputReservationWireGuardRejectsStateReplacement(t *testing.T) {
	scopedReservationConfigFixture(t, "7:chat")
	outputReservationTestMode(t, "off")
	scopedReservationRequestFixture(t, 7, 7, func(c *gin.Context, info *relaycommon.RelayInfo) {
		require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
		_, next := outputReservationFixture(t, "c")
		next.UserId = 7
		operation_setting.GetQuotaSetting().OutputReserveMode = "enforce"
		rejected := PrepareTextOutputReservation(c, next, &types.TokenCountMeta{MaxTokens: 20})
		require.NotNil(t, rejected)
		require.Contains(t, rejected.Error(), invalidScopedTextReservationBinding)
		require.Nil(t, next.OutputReservation)
	})
	// A genuinely separate global request is not tainted by another scope.
	scopedReservationRequestFixture(t, 7, 7, func(c *gin.Context, next *relaycommon.RelayInfo) {
		require.Nil(t, PrepareTextOutputReservation(c, next, &types.TokenCountMeta{MaxTokens: 20}))
		hold := &outputReservationStub{held: 20}
		next.Billing = hold
		const body = `{"model":"gpt-4","messages":[{"role":"user","content":"hi"}],"max_tokens":200}`
		require.Nil(t, ValidateTextOutputReservationHTTP(c, scopedReservationWireRequest(t, body), next))
		require.Equal(t, 1, hold.calls)
	})
}
