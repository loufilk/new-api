package requestplugin

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const channelBoundReportPlugin = `export const meta = {apiVersion: 1, key: "rp-early-release", name: "EarlyRelease", version: "1.0.0", author: {name: "Test"},
  configSchema: {type: "object", properties: {url: {type: "string", title: "URL", format: "url"}}}};
export function report(ctx, record) {
  const request = record.request || null;
  const body = request && request.body ? request.body : null;
  const sent = {hasRequest: !!request, hasBody: !!body, model: body ? body.model : null,
    contentLength: body && body.messages ? body.messages[0].content.length : -1, responseBytes: record.response.bytes};
  utils.fetch({url: ctx.config.url, method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify(sent)});
}`

func TestChannelBoundReportBlocksClientBodyEarlyRelease(t *testing.T) {
	server, received := newService(t)
	setupPlugins(t, `[]`)
	plugin, err := jsplugin.DefaultRegistry.Register(channelBoundReportPlugin, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(plugin.Meta.Key) })
	setInstances(t, `[{"id":"sink","name":"Sink","plugin":"rp-early-release","enabled":true,"config":{"url":"`+server.URL+`/report"}}]`)
	consumeLogs := common.LogConsumeEnabled
	common.LogConsumeEnabled = false
	t.Cleanup(func() { common.LogConsumeEnabled = consumeLogs })

	content := strings.Repeat("a ", 600000)
	body := `{"model":"gpt","stream":true,"messages":[{"role":"user","content":"` + content + `"}]}`
	c, _ := reportContext(t, body, time.Now().Add(-time.Second))
	steps, record, apiErr := Ingress(c, types.RelayFormatOpenAI)
	require.Nil(t, apiErr)
	info := newInfo("sink")
	info.SetRequestPluginIngress(steps, record)

	storage, err := common.GetBodyStorage(c)
	require.NoError(t, err)
	info.ReleaseRequestPayload = storage.Size() > service.MaxScopedTextIngressBytes
	info.ClientBodyEarlyRelease = info.ReleaseRequestPayload
	assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyRequestPluginNeedsClientBody))

	// Channel attempt brings the report instance into scope.
	common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{RequestPlugins: []string{"sink"}})
	finishReply := Reply(c, types.RelayFormatOpenAI, info)
	assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyRequestPluginNeedsClientBody))

	info.RequestPayloadReleased, info.UpstreamBodyDone = true, true
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	sizeBefore := c.Writer.Size()
	_, _ = c.Writer.WriteString("data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
	if c.Writer.Size() > max(sizeBefore, 0) {
		info.ReleaseClientBodyEarly(c)
	}
	assert.False(t, info.ClientBodyReleased)
	assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyClientBodyReleased))

	_, _ = c.Writer.WriteString("data: [DONE]\n\n")
	finishReply()
	Report(c, types.RelayFormatOpenAI, info, nil, nil)

	request := receive(t, received)
	var got struct {
		HasRequest    bool   `json:"hasRequest"`
		HasBody       bool   `json:"hasBody"`
		Model         string `json:"model"`
		ContentLength int    `json:"contentLength"`
	}
	require.NoError(t, json.Unmarshal([]byte(request.Body), &got))
	assert.True(t, got.HasRequest)
	assert.True(t, got.HasBody)
	assert.Equal(t, "gpt", got.Model)
	assert.Equal(t, len(content), got.ContentLength)
}
