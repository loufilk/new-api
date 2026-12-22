package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestArrearsFloodGuardRefusesBeforeReadingTheBody(t *testing.T) {
	const userID = 7411
	previousDB := model.DB
	previousType := common.MainDatabaseType()
	previousAdmission := common.GetRelayAdmissionConfig()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSubscription{}))
	model.DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.SetRelayAdmissionConfig(common.RelayAdmissionConfig{ArrearsRejectThreshold: 2})
	t.Cleanup(func() {
		service.ClearArrearsFlood(userID)
		model.InvalidateSpeedBillingAccount(userID)
		common.SetRelayAdmissionConfig(previousAdmission)
		common.SetMainDatabaseType(previousType)
		model.DB = previousDB
	})
	require.NoError(t, db.Create(&model.User{Id: userID, Username: "arrears-guard", Password: "not-used-here",
		Quota: -5_500_000, QuotaPaid: -5_500_000}).Error)

	gin.SetMode(gin.TestMode)
	bodiesRead := 0
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("id", userID)
		c.Set(common.RequestIdKey, "req-arrears")
	})
	engine.Use(ArrearsFloodGuard())
	relay := func(c *gin.Context) {
		_, _ = io.Copy(io.Discard, c.Request.Body)
		bodiesRead++
		c.Status(http.StatusNoContent)
	}
	engine.POST("/v1/chat/completions", relay)
	engine.POST("/v1/messages", relay)
	engine.POST("/v1beta/models/*path", relay)
	send := func(path string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"m"}`)))
		return recorder
	}

	assert.Equal(t, http.StatusNoContent, send("/v1/chat/completions").Code, "an account in debt still reaches billing")
	service.NoteArrearsRefusal(userID, time.Now())
	assert.Equal(t, http.StatusNoContent, send("/v1/chat/completions").Code, "one billing refusal is below the threshold")
	service.NoteArrearsRefusal(userID, time.Now())
	require.Equal(t, 2, bodiesRead)

	openAI := send("/v1/chat/completions")
	assert.Equal(t, http.StatusForbidden, openAI.Code)
	assert.JSONEq(t, `{"error":{"message":"insufficient speed billing quota: available balance (request id: req-arrears)","type":"new_api_error","param":"","code":"insufficient_user_quota"}}`, openAI.Body.String())
	claude := send("/v1/messages")
	assert.Equal(t, http.StatusForbidden, claude.Code)
	assert.JSONEq(t, `{"type":"error","error":{"type":"new_api_error","message":"insufficient speed billing quota: available balance (request id: req-arrears)"}}`, claude.Body.String())
	gemini := send("/v1beta/models/gemini-pro:generateContent")
	assert.Equal(t, http.StatusForbidden, gemini.Code)
	assert.Contains(t, gemini.Body.String(), "insufficient speed billing quota: available balance")
	assert.Equal(t, 2, bodiesRead, "refused requests never reach the body")

	// A top-up invalidates the cached account; the next request is let
	// through and the flood is forgotten.
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", userID).Updates(map[string]any{"quota": 1000, "quota_paid": 1000}).Error)
	model.InvalidateSpeedBillingAccount(userID)
	assert.Equal(t, http.StatusNoContent, send("/v1/chat/completions").Code)
	active, _ := service.ArrearsFloodActive(userID, 2, time.Now())
	assert.False(t, active)
}
