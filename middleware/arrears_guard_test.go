package middleware

import (
	"context"
	"errors"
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
	now := time.Unix(1_800_000_000, 0)
	bodiesRead := 0
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("id", userID)
		c.Set(common.RequestIdKey, "req-arrears")
	})
	engine.Use(arrearsFloodGuard(func() time.Time { return now }, model.GetSpeedBillingAccount))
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
	service.NoteArrearsRefusal(userID, now)
	assert.Equal(t, http.StatusNoContent, send("/v1/chat/completions").Code, "one billing refusal is below the threshold")
	service.NoteArrearsRefusal(userID, now)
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

	// A top-up invalidates the cached account; at the next due check the
	// request is let through and the flood is forgotten.
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", userID).Updates(map[string]any{"quota": 1000, "quota_paid": 1000}).Error)
	model.InvalidateSpeedBillingAccount(userID)
	now = now.Add(time.Second)
	assert.Equal(t, http.StatusNoContent, send("/v1/chat/completions").Code)
	active, _ := service.ArrearsFloodActive(userID, 2, now)
	assert.False(t, active)
}

func TestArrearsFloodGuardCachesDecisionAndBacksOffLookups(t *testing.T) {
	const userID = 7412
	previousAdmission := common.GetRelayAdmissionConfig()
	common.SetRelayAdmissionConfig(common.RelayAdmissionConfig{ArrearsRejectThreshold: 2})
	t.Cleanup(func() {
		service.ClearArrearsFlood(userID)
		common.SetRelayAdmissionConfig(previousAdmission)
	})

	now := time.Unix(1_800_000_000, 0)
	lookups := 0
	account := model.SpeedBillingAccount{Paid: -100}
	var lookupErr error

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("id", userID)
		c.Set(common.RequestIdKey, "req-cache")
	})
	engine.Use(arrearsFloodGuard(func() time.Time { return now }, func(_ context.Context, _ int) (model.SpeedBillingAccount, error) {
		lookups++
		return account, lookupErr
	}))
	engine.POST("/v1/chat/completions", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	send := func() int {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`)))
		return rec.Code
	}

	service.NoteArrearsRefusal(userID, now)
	service.NoteArrearsRefusal(userID, now)

	// Lookup error before any confirmation lets the request through and claims
	// the 1s interval; the next lookup happens at +1s.
	lookupErr = errors.New("db down")
	assert.Equal(t, http.StatusNoContent, send())
	assert.Equal(t, 1, lookups)

	// First confirmed exhausted lookup at +1s backs off to 2s; N requests cause 0 lookups.
	now = now.Add(time.Second)
	lookupErr = nil
	assert.Equal(t, http.StatusForbidden, send())
	assert.Equal(t, 2, lookups)
	for range 5 {
		assert.Equal(t, http.StatusForbidden, send())
	}
	assert.Equal(t, 2, lookups)

	// Lookup error after confirmation keeps refusing and backs off to 4s.
	now = now.Add(2 * time.Second)
	lookupErr = errors.New("db down")
	assert.Equal(t, http.StatusForbidden, send())
	assert.Equal(t, 3, lookups)
	now = now.Add(2 * time.Second)
	assert.Equal(t, http.StatusForbidden, send())
	assert.Equal(t, 3, lookups, "still within 4s backoff window")

	// Funds added: let through at next due check (at +4s) and state cleared.
	now = now.Add(2 * time.Second)
	lookupErr = nil
	account = model.SpeedBillingAccount{Paid: 1000}
	assert.Equal(t, http.StatusNoContent, send())
	assert.Equal(t, 4, lookups)
	active, _ := service.ArrearsFloodActive(userID, 2, now)
	assert.False(t, active)
}

func TestArrearsFloodGuardClaimsDueCheckForSingleCaller(t *testing.T) {
	for _, tc := range []struct {
		name      string
		lookupErr error
	}{
		{name: "exhausted lookup", lookupErr: nil},
		{name: "failing lookup", lookupErr: errors.New("db down")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const userID = 7413
			previousAdmission := common.GetRelayAdmissionConfig()
			common.SetRelayAdmissionConfig(common.RelayAdmissionConfig{ArrearsRejectThreshold: 2})
			t.Cleanup(func() {
				service.ClearArrearsFlood(userID)
				common.SetRelayAdmissionConfig(previousAdmission)
			})

			now := time.Unix(1_800_000_000, 0)
			lookups := 0
			nestedActive := false
			var nestedRecorder *httptest.ResponseRecorder
			var send func() *httptest.ResponseRecorder

			gin.SetMode(gin.TestMode)
			engine := gin.New()
			engine.Use(func(c *gin.Context) {
				c.Set("id", userID)
				c.Set(common.RequestIdKey, "req-claim")
			})
			engine.Use(arrearsFloodGuard(func() time.Time { return now }, func(_ context.Context, _ int) (model.SpeedBillingAccount, error) {
				lookups++
				if nestedActive {
					nestedActive = false
					nestedRecorder = send()
					return model.SpeedBillingAccount{Paid: -100}, tc.lookupErr
				}
				return model.SpeedBillingAccount{Paid: -100}, nil
			}))
			engine.POST("/v1/chat/completions", func(c *gin.Context) {
				c.Status(http.StatusNoContent)
			})
			send = func() *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				engine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`)))
				return rec
			}

			service.NoteArrearsRefusal(userID, now)
			service.NoteArrearsRefusal(userID, now)
			require.Equal(t, http.StatusForbidden, send().Code)
			require.Equal(t, 1, lookups)

			// Advance to the due check; while the claimant's lookup runs, a second
			// request for the same user at the same time is refused without a lookup.
			now = now.Add(time.Second)
			lookups = 0
			nestedActive = true
			assert.Equal(t, http.StatusForbidden, send().Code)
			require.NotNil(t, nestedRecorder)
			assert.Equal(t, http.StatusForbidden, nestedRecorder.Code)
			assert.Contains(t, nestedRecorder.Body.String(), "insufficient_user_quota")
			assert.Equal(t, 1, lookups)
		})
	}
}

func TestArrearsFloodGuardBoundsRefusalOnFailingLookups(t *testing.T) {
	const userID = 7414
	previousAdmission := common.GetRelayAdmissionConfig()
	common.SetRelayAdmissionConfig(common.RelayAdmissionConfig{ArrearsRejectThreshold: 2})
	t.Cleanup(func() {
		service.ClearArrearsFlood(userID)
		common.SetRelayAdmissionConfig(previousAdmission)
	})

	start := time.Unix(1_800_000_000, 0)
	now := start
	lookups := 0
	var lookupErr error

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("id", userID)
		c.Set(common.RequestIdKey, "req-bound")
	})
	engine.Use(arrearsFloodGuard(func() time.Time { return now }, func(_ context.Context, _ int) (model.SpeedBillingAccount, error) {
		lookups++
		return model.SpeedBillingAccount{Paid: -100}, lookupErr
	}))
	engine.POST("/v1/chat/completions", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	send := func() int {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`)))
		return rec.Code
	}

	service.NoteArrearsRefusal(userID, start)
	service.NoteArrearsRefusal(userID, start)

	// Confirmed exhausted at t+0.
	assert.Equal(t, http.StatusForbidden, send())
	assert.Equal(t, 1, lookups)

	// Lookups fail from t+1 onward: refused up to t+14s, let through from t+15s,
	// with at most one lookup per backoff interval (t+1, t+3, t+7, t+12, t+17).
	// At t+10s the carried window emits one probe to billing; billing refuses
	// it (NoteArrearsRefusal) so the flood stays active.
	lookupErr = errors.New("db down")
	for _, tc := range []struct {
		offset      time.Duration
		wantCode    int
		wantLookups int
		isProbe     bool
	}{
		{time.Second, http.StatusForbidden, 2, false},
		{2 * time.Second, http.StatusForbidden, 2, false},
		{3 * time.Second, http.StatusForbidden, 3, false},
		{5 * time.Second, http.StatusForbidden, 3, false},
		{7 * time.Second, http.StatusForbidden, 4, false},
		{9 * time.Second, http.StatusForbidden, 4, false},
		{10 * time.Second, http.StatusNoContent, 4, true},
		{12 * time.Second, http.StatusForbidden, 5, false},
		{14 * time.Second, http.StatusForbidden, 5, false},
		{15 * time.Second, http.StatusNoContent, 5, false},
		{15 * time.Second, http.StatusNoContent, 5, false},
		{17 * time.Second, http.StatusNoContent, 6, false},
	} {
		now = start.Add(tc.offset)
		if tc.isProbe {
			// Simulate billing refusing the carried-window probe.
			rec := httptest.NewRecorder()
			probeEngine := gin.New()
			probeEngine.Use(func(c *gin.Context) {
				c.Set("id", userID)
				c.Set(common.RequestIdKey, "req-bound")
			})
			probeEngine.Use(arrearsFloodGuard(func() time.Time { return now }, func(_ context.Context, _ int) (model.SpeedBillingAccount, error) {
				lookups++
				return model.SpeedBillingAccount{Paid: -100}, lookupErr
			}))
			probeEngine.POST("/v1/chat/completions", func(c *gin.Context) {
				service.NoteArrearsRefusal(userID, now)
				c.Status(http.StatusNoContent)
			})
			probeEngine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`)))
			assert.Equal(t, tc.wantCode, rec.Code, "offset %s", tc.offset)
		} else {
			assert.Equal(t, tc.wantCode, send(), "offset %s", tc.offset)
		}
		assert.Equal(t, tc.wantLookups, lookups, "offset %s", tc.offset)
	}
}

func TestArrearsFloodGuardSurvivesOneFailedCheckAtMaxInterval(t *testing.T) {
	const userID = 7416
	previousAdmission := common.GetRelayAdmissionConfig()
	common.SetRelayAdmissionConfig(common.RelayAdmissionConfig{ArrearsRejectThreshold: 2})
	t.Cleanup(func() {
		service.ClearArrearsFlood(userID)
		common.SetRelayAdmissionConfig(previousAdmission)
	})

	start := time.Unix(1_800_000_000, 0)
	now := start
	lookups := 0
	var lookupErr error
	reenter := false
	nestedCode := 0
	var send func() int

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("id", userID)
		c.Set(common.RequestIdKey, "req-survive")
	})
	engine.Use(arrearsFloodGuard(func() time.Time { return now }, func(_ context.Context, _ int) (model.SpeedBillingAccount, error) {
		lookups++
		if reenter {
			reenter = false
			nestedCode = send()
		}
		return model.SpeedBillingAccount{Paid: -100}, lookupErr
	}))
	engine.POST("/v1/chat/completions", func(c *gin.Context) {
		service.NoteArrearsRefusal(userID, now)
		c.Status(http.StatusNoContent)
	})
	send = func() int {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`)))
		return rec.Code
	}

	service.NoteArrearsRefusal(userID, start)
	service.NoteArrearsRefusal(userID, start)

	// Confirm at t+0, t+1, t+3, t+7 so the cadence reaches 5s.
	for _, offset := range []time.Duration{0, time.Second, 3 * time.Second, 7 * time.Second} {
		now = start.Add(offset)
		require.Equal(t, http.StatusForbidden, send(), "offset %s", offset)
	}
	require.Equal(t, 4, lookups)

	// Consume the carried-window probe at t+10s (refused by billing).
	now = start.Add(10 * time.Second)
	require.Equal(t, http.StatusNoContent, send())
	require.Equal(t, 4, lookups)

	// Single failed check at t+12s (interval stays 5s, next check at t+17s).
	now = start.Add(12 * time.Second)
	lookupErr = errors.New("db down")
	require.Equal(t, http.StatusForbidden, send())
	require.Equal(t, 5, lookups)

	// Check at t+17s succeeds; a nested request arriving while that lookup is
	// in progress is still refused because the confirmation at t+7s is 10s old
	// (< 15s max age).
	now = start.Add(17 * time.Second)
	lookupErr = nil
	reenter = true
	assert.Equal(t, http.StatusForbidden, send())
	assert.Equal(t, http.StatusForbidden, nestedCode)
	assert.Equal(t, 6, lookups)
}

func TestArrearsFloodGuardClaimsBeforeFirstConfirmation(t *testing.T) {
	const userID = 7415
	previousAdmission := common.GetRelayAdmissionConfig()
	common.SetRelayAdmissionConfig(common.RelayAdmissionConfig{ArrearsRejectThreshold: 2})
	t.Cleanup(func() {
		service.ClearArrearsFlood(userID)
		common.SetRelayAdmissionConfig(previousAdmission)
	})

	start := time.Unix(1_800_000_000, 0)
	now := start
	lookups := 0
	nestedLeft := 3
	var nestedCodes []int
	var send func() int

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("id", userID)
		c.Set(common.RequestIdKey, "req-first-claim")
	})
	engine.Use(arrearsFloodGuard(func() time.Time { return now }, func(_ context.Context, _ int) (model.SpeedBillingAccount, error) {
		lookups++
		for nestedLeft > 0 {
			nestedLeft--
			nestedCodes = append(nestedCodes, send())
		}
		return model.SpeedBillingAccount{Paid: -100}, nil
	}))
	engine.POST("/v1/chat/completions", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	send = func() int {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`)))
		return rec.Code
	}

	service.NoteArrearsRefusal(userID, start)
	service.NoteArrearsRefusal(userID, start)

	// Four concurrent requests before first confirmation: 1 lookup, 3 nested
	// requests let through, claimant refused, next check due at +1s.
	assert.Equal(t, http.StatusForbidden, send())
	assert.Equal(t, 1, lookups)
	assert.Equal(t, []int{http.StatusNoContent, http.StatusNoContent, http.StatusNoContent}, nestedCodes)

	now = start.Add(999 * time.Millisecond)
	assert.Equal(t, http.StatusForbidden, send())
	assert.Equal(t, 1, lookups)

	now = start.Add(time.Second)
	assert.Equal(t, http.StatusForbidden, send())
	assert.Equal(t, 2, lookups)
}
