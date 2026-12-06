package providerplugin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlaygroundPluginBindingAndHooksKeepOriginalRequestPath(t *testing.T) {
	registry := jsplugin.NewRegistry()
	plugin, err := registry.Register(`
export const meta = {apiVersion:1,key:"pg-route",name:"Playground route",version:"1.0.0",author:{name:"Test"},relay:[{incoming_path:"/v1/chat/completions",upstream_path:"/chat"}]};
`, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, registry.Unregister(plugin.Meta.Key)) })
	for _, path := range []string{"/pg/chat/completions", "/v1/chat/completions"} {
		t.Run(path, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, path+"?q=1", nil)
			common.SetContextKey(c, constant.ContextKeyProviderPlugin, jsplugin.PinnedPlugin{Plugin: plugin})
			info := &relaycommon.RelayInfo{OriginModelName: "model", RequestURLPath: path, ChannelMeta: &relaycommon.ChannelMeta{
				ChannelType: constant.ChannelTypeTaskPlugin, ChannelOtherSettings: dto.ChannelOtherSettings{},
			}}
			a := &Adaptor{}
			require.NoError(t, a.bind(c, info))
			assert.Equal(t, "/chat", a.route.UpstreamPath)
			assert.Equal(t, "/v1/chat/completions", a.hookContext(c, info).Path)
			assert.Equal(t, path, c.Request.URL.Path)
			assert.Equal(t, "q=1", c.Request.URL.RawQuery)
		})
	}
}
