package relay

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertedOutboundHookOrderAndStops(t *testing.T) {
	require.NoError(t, i18n.Init())
	plugin, err := jsplugin.DefaultRegistry.Register(`
export const meta = {apiVersion:1,key:"converted-hooks-order-test",name:"Converted hooks order",version:"1.0.0",author:{name:"Test"}};
export function outbound(ctx, req) {
  if (req.body.temperature === 9) return {action:"reject",code:"outbound_stop",message:"Outbound stopped"};
  return {action:"continue",effects:[{type:"json.patch",ops:[{op:"add",path:"/stage_marker",value:"outbound"}]}]};
}
export function egress(ctx, req) {
  if (req.body.stage_marker !== "overridden") return {action:"reject",code:"egress_stop",message:"Egress stopped"};
  return {action:"continue"};
}`, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, jsplugin.DefaultRegistry.Unregister(plugin.Meta.Key)) })
	previous, err := common.Marshal(request_plugin_setting.GetInstances())
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: `[{"id":"converted-hooks-order-test","name":"Converted hooks order","plugin":"converted-hooks-order-test","enabled":true,"global":true}]`}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: string(previous)}))
	})

	rewrite := map[string]any{"operations": []any{map[string]any{
		"path": "stage_marker", "mode": "set", "value": "overridden",
	}}}
	requestValueError := map[string]any{"operations": []any{map[string]any{
		"path": "stage_marker", "mode": "set", "value": "overridden",
		"conditions": []any{map[string]any{"path": "temperature", "mode": "gt", "value": 1}},
	}}}
	invalidRule := map[string]any{"operations": []any{map[string]any{
		"path": "stage_marker", "mode": "set", "value": "overridden",
		"conditions": []any{map[string]any{"path": "temperature", "mode": "between", "value": 1}},
	}}}
	for _, tc := range []struct {
		name, body, message string
		override            map[string]any
		code                types.ErrorCode
		status              int
		stages              []string
	}{
		{"ordered success", `{"model":"m","temperature":2}`, "", rewrite, "", 0, []string{"outbound", "egress"}},
		{"outbound rejects before invalid rule", `{"model":"m","temperature":9}`, "outbound_stop", invalidRule, types.ErrorCodeRequestRejected, http.StatusBadRequest, []string{"outbound"}},
		{"request override error before egress", `{"model":"m","temperature":"hot"}`, "", requestValueError, types.ErrorCodeInvalidRequest, http.StatusBadRequest, []string{"outbound"}},
		{"channel override error before egress", `{"model":"m","temperature":2}`, "", invalidRule, types.ErrorCodeChannelParamOverrideInvalid, http.StatusInternalServerError, []string{"outbound"}},
		{"egress rejects final bytes", `{"model":"m","temperature":2}`, "egress_stop", nil, types.ErrorCodeRequestRejected, http.StatusBadRequest, []string{"outbound", "egress"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			t.Cleanup(func() { common.CleanupBodyStorage(c) })
			_, _, ingressErr := requestplugin.Ingress(c, types.RelayFormatOpenAI)
			require.Nil(t, ingressErr)
			info := &relaycommon.RelayInfo{
				RelayFormat: types.RelayFormatOpenAI,
				ChannelMeta: &relaycommon.ChannelMeta{ParamOverride: tc.override},
			}
			got, apiErr := applyConvertedOutboundHooks(c, info, []byte(tc.body))
			stages := make([]string, 0, len(info.RequestPluginSteps))
			for _, step := range info.RequestPluginSteps {
				stages = append(stages, step.Stage)
			}
			assert.Equal(t, tc.stages, stages)
			if tc.code == "" {
				require.Nil(t, apiErr)
				assert.JSONEq(t, `{"model":"m","temperature":2,"stage_marker":"overridden"}`, string(got))
				return
			}
			require.NotNil(t, apiErr)
			assert.Equal(t, tc.code, apiErr.GetErrorCode())
			assert.Equal(t, tc.status, apiErr.StatusCode)
			assert.True(t, types.IsSkipRetryError(apiErr))
			if tc.message != "" {
				assert.Contains(t, apiErr.Error(), tc.message)
			}
		})
	}
}

func TestConvertedOutboundHooksNoopPreservesBytes(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}
	body := []byte("{ \"model\": \"m\" }\n")
	got, apiErr := applyConvertedOutboundHooks(c, info, body)
	require.Nil(t, apiErr)
	assert.Equal(t, body, got)
}
