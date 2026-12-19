package dto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// With the default codec nothing is borrowed; the host test in relay/helper
// covers that. Here: both entry points decode a request the same way.
func TestClaudeRequestNoCopyDecodesLikeUnmarshalJSON(t *testing.T) {
	image := strings.Repeat("aGVsbG8gd29ybGQh", 64)
	body := []byte(`{"model":"claude-sonnet","max_tokens":64,"system":"be brief",` +
		`"tools":[{"name":"lookup","input_schema":{"type":"object","properties":{"zeta":{"type":"string"},"alpha":{"type":"string"}}}}],` +
		`"messages":[{"role":"user","content":[{"type":"text","text":"what is this?"},` +
		`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + image + `"}}]}]}`)

	var copied, borrowed ClaudeRequest
	require.NoError(t, copied.UnmarshalJSON(body))
	require.NoError(t, borrowed.UnmarshalJSONNoCopy(body))
	assert.Equal(t, copied, borrowed)
	assert.Equal(t, `[{"name":"lookup","input_schema":{"type":"object","properties":{"zeta":{"type":"string"},"alpha":{"type":"string"}}}}]`,
		string(borrowed.Tools.(json.RawMessage)), "tools keep their bytes, property order included")

	var absent ClaudeRequest
	require.NoError(t, absent.UnmarshalJSONNoCopy([]byte(`{"model":"claude-sonnet","tools":null,"messages":[]}`)))
	assert.Nil(t, absent.Tools, "a null tools value stays absent")
	assert.Error(t, new(ClaudeRequest).UnmarshalJSONNoCopy([]byte(`{"model":"claude-sonnet"} trailing`)))
}
