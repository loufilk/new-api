package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateOptionRejectsNegativeClaudeDefaultMaxTokens(t *testing.T) {
	response := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(response)
	context.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/option/",
		strings.NewReader(`{"key":"claude.default_max_tokens","value":"{\"default\":-1}"}`),
	)

	UpdateOption(context)

	assert.Equal(t, http.StatusOK, response.Code)
	var payload struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
	assert.False(t, payload.Success)
	assert.Contains(t, payload.Message, "-1")
}

func TestClaudeModelHeaderOptionValidatesBeforeWritingPostgres(t *testing.T) {
	db := setupGroupRenameControllerTest(t)
	require.NoError(t, db.AutoMigrate(&model.SystemSyncTopic{}, &model.SystemTask{}))
	cfg := model_setting.GetClaudeSettings()
	prev := cfg.HeadersSettings
	t.Cleanup(func() { cfg.HeadersSettings = prev })
	const key = "claude.model_headers_settings"
	const original = `{"m":{"X-Test":["previous"]}}`
	require.NoError(t, db.Create(&model.Option{Key: key, Value: original}).Error)
	put := func(value string) bool {
		c, w := newGroupRenameContext(t, http.MethodPut, "/api/option/", map[string]any{"key": key, "value": value}, 1)
		UpdateOption(c)
		var result struct{ Success bool }
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
		return result.Success
	}
	for _, raw := range []string{
		`{"m":{"Bad Header":["x"]}}`,
		`{"m":{"X-Test":["first"],"x-test":["second"]}}`,
		`{"m":{"X-Test":["a\r\nb"]}}`,
		`{"m":{"X-Test":"text"}}`,
		`{"m":{"X-Test":[null]}}`,
		`{"m":{"X-Test":[]}}`,
		`{"m":{"X-Test":["  "]}}`,
		`null`,
	} {
		require.False(t, put(raw), raw)
		var row model.Option
		require.NoError(t, db.Where(&model.Option{Key: key}).First(&row).Error)
		assert.JSONEq(t, original, row.Value)
	}
	require.True(t, put(`{"m":{"X-Test":["one","two,three"]}}`))
	assert.Equal(t, []string{"one", "two,three"}, cfg.HeadersSettings["m"]["X-Test"])
	require.True(t, put(`{}`))
}
