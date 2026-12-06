package service

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

// These tests only construct final HTTP requests and use a hold stub. They
// neither create a transport nor establish an upper bound for a real provider.
func TestTextOutputReservationGlobalEnforceFinalControls(t *testing.T) {
	scopedReservationConfigFixture(t, "")
	for _, format := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatClaude, types.RelayFormatOpenAIResponses} {
		for _, tail := range []string{
			`,"functions":[{"name":"synthetic_marker"}]`,
			`,"function_call":{"name":"synthetic_marker"}`,
			`,"search_parameters":{"mode":"on"}`,
			`,"enable_search":true`,
			`,"search_options":{"forced_search":true}`,
			`,"extra_body":{"hidden":"synthetic_marker"}`,
			`,"mcp_servers":[{"type":"url","url":"https://synthetic.invalid"}]`,
			`,"container":"synthetic_marker"`,
			`,"context_management":{"edits":[{"type":"synthetic_marker"}]}`,
			`,"MCP_SERVERS":null`,
			`,"container":"synthetic_marker","container":null`,
			`,"\u0063ontext_management":{}`,
			`,"\u017fearch_parameters":false`,
		} {
			t.Run(string(format)+tail, func(t *testing.T) {
				outputReservationTestMode(t, "enforce")
				c, info := outputReservationFixture(t, "c")
				require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
				info.FinalRequestRelayFormat = format
				hold := &outputReservationStub{held: 20}
				info.Billing = hold
				body := `{"model":"gpt-4","messages":[{"role":"user","content":"hi"}],"max_tokens":200`
				if format == types.RelayFormatOpenAIResponses {
					body = `{"model":"gpt-4","input":"hi","max_output_tokens":200`
				}
				body += tail + `}`
				req := scopedReservationWireRequest(t, body)
				req.Header.Set("X-Fixture", "unchanged")
				apiErr := ValidateTextOutputReservationHTTP(c, req, info)
				require.NotNil(t, apiErr)
				require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
				require.Equal(t, "output_reservation_unsupported", string(apiErr.GetErrorCode()))
				require.True(t, types.IsSkipRetryError(apiErr))
				require.Equal(t, "unsupported_payload", info.OutputReservation.Status)
				require.Zero(t, hold.calls)
				require.Equal(t, 20, hold.held)
				require.NotContains(t, apiErr.Error(), "synthetic_marker")
				require.Equal(t, "unchanged", req.Header.Get("X-Fixture"))
				remaining, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				require.Equal(t, body, string(remaining))
			})
		}
	}
}

func TestTextOutputReservationClaudeContextSurvivesDTOButIsNotBounded(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"mcp_servers", `[{"type":"url","url":"https://synthetic.invalid"}]`},
		{"container", `"synthetic"`},
		{"context_management", `{"edits":[{"type":"synthetic"}]}`},
	} {
		t.Run(tc.key, func(t *testing.T) {
			body := `{"model":"claude-fixture","messages":[{"role":"user","content":"hi"}],"max_tokens":200,"` + tc.key + `":` + tc.value + `}`
			var request dto.ClaudeRequest
			require.NoError(t, common.Unmarshal([]byte(body), &request))
			wire, err := common.Marshal(&request)
			require.NoError(t, err)
			var fields map[string]common.RawMessage
			require.NoError(t, common.Unmarshal(wire, &fields))
			require.Contains(t, fields, tc.key)
			_, _, err = textReservationPayloadForScope(wire, types.RelayFormatClaude, true)
			require.Error(t, err)
			// Observation retains its old inspection result, not a new rejection.
			limit, _, err := textReservationPayload(wire, types.RelayFormatClaude)
			require.NoError(t, err)
			require.Equal(t, 200, limit)
		})
	}
}

func TestTextOutputReservationGlobalObservationKeepsOpaqueWire(t *testing.T) {
	scopedReservationConfigFixture(t, "")
	for _, mode := range []string{"off", "observe"} {
		for _, tail := range []string{
			`,"extra_body":{"synthetic":"opaque"}`,
			`,"mcp_servers":[]`,
			`,"container":"existing"`,
			`,"context_management":{"edits":[]}`,
		} {
			t.Run(mode+tail, func(t *testing.T) {
				outputReservationTestMode(t, mode)
				c, info := outputReservationFixture(t, "c")
				require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
				hold := &outputReservationStub{held: 20}
				info.Billing = hold
				body := strings.TrimSuffix(scopedReservationPlainWire, "}") + tail + `}`
				req := scopedReservationWireRequest(t, body)
				require.Nil(t, ValidateTextOutputReservationHTTP(c, req, info))
				require.Zero(t, hold.calls)
				require.Equal(t, 20, hold.held)
				if mode == "off" {
					require.Nil(t, info.OutputReservation)
				} else {
					require.Equal(t, "would_reserve", info.OutputReservation.Status)
				}
				remaining, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				require.Equal(t, body, string(remaining))
			})
		}
	}
}

func TestTextOutputReservationGlobalCapturedModeAndLateOverride(t *testing.T) {
	scopedReservationConfigFixture(t, "")
	outputReservationTestMode(t, "enforce")
	c, info := outputReservationFixture(t, "c")
	require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
	hold := &outputReservationStub{held: 20}
	info.Billing = hold
	// Literal control names in ordinary text and empty native tool lists do not
	// introduce remote context. Nonempty tools remain unsupported as before.
	body := strings.TrimSuffix(scopedReservationPlainWire, "}") + `,"tools":[]}`
	require.Nil(t, ValidateTextOutputReservationHTTP(c, scopedReservationWireRequest(t, body), info))
	require.Equal(t, 1, hold.calls)
	require.Equal(t, 200, hold.held)
	operation_setting.GetQuotaSetting().OutputReserveMode = "off"
	info.RetryIndex++
	body = strings.TrimSuffix(scopedReservationPlainWire, "}") + `,"container":"late-override"}`
	require.NotNil(t, ValidateTextOutputReservationHTTP(c, scopedReservationWireRequest(t, body), info))
	require.Equal(t, 1, hold.calls)
	require.Equal(t, 200, hold.held)

	operation_setting.GetQuotaSetting().OutputReserveMode = "observe"
	c, info = outputReservationFixture(t, "c")
	require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
	hold = &outputReservationStub{held: 20}
	info.Billing = hold
	operation_setting.GetQuotaSetting().OutputReserveMode = "enforce"
	require.Nil(t, ValidateTextOutputReservationHTTP(c, scopedReservationWireRequest(t, body), info))
	require.Equal(t, "would_reserve", info.OutputReservation.Status)
	require.Zero(t, hold.calls)
}

func TestTextOutputReservationStrictFinalControlKeys(t *testing.T) {
	scopedReservationConfigFixture(t, "")
	for _, body := range []string{
		`{"messages":[{"role":"user","content":"hi"}],"max_tokens":300000,"max_tokens":20}`,
		`{"messages":[{"role":"user","content":"hi"}],"max_tokens":20,"max_tokens":300000}`,
		`{"messages":[{"role":"user","content":"hi"}],"max_tokens":200,"\u006dax_tokens":20}`,
		`{"messages":[{"role":"user","content":"hi"}],"Max_Tokens":20}`,
		`{"messages":[{"role":"user","content":"hi"}],"max_tokens":20,"Messages":[]}`,
		`{"messages":[],"max_tokens":20,"Tools":[{"type":"web_search"}]}`,
		`{"messages":[],"max_tokens":20,"N":2}`,
		`{"messages":[],"max_tokens":20,"model":"one","model":"two"}`,
	} {
		t.Run(body, func(t *testing.T) {
			outputReservationTestMode(t, "enforce")
			c, info := outputReservationFixture(t, "c")
			require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
			hold := &outputReservationStub{held: 20}
			info.Billing = hold
			req := scopedReservationWireRequest(t, body)
			require.NotNil(t, ValidateTextOutputReservationHTTP(c, req, info))
			require.Zero(t, hold.calls)
			remaining, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.Equal(t, body, string(remaining))
		})
	}
	// Distinct native limit fields retain their existing conservative max rule.
	limit, _, err := textReservationPayloadForScope([]byte(`{"messages":[{"role":"user","content":"hi"}],"max_tokens":20,"max_completion_tokens":200}`), types.RelayFormatOpenAI, true)
	require.NoError(t, err)
	require.Equal(t, 200, limit)
	// Do not canonicalize or reinterpret observation data in this change.
	body := []byte(`{"messages":[{"role":"user","content":"hi"}],"max_tokens":200,"max_tokens":20}`)
	limit, _, err = textReservationPayloadForScope(body, types.RelayFormatOpenAI, false)
	require.NoError(t, err)
	require.Equal(t, 20, limit)
}
