package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRefreshAuthStorageFailurePreservesCookiePostgres(t *testing.T) {
	if os.Getenv("TEST_SECURITY_DIALECT") != "postgres" || os.Getenv("TEST_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL security fixture")
	}
	user, _ := setupSecurityEnrollmentTest(t)
	bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "refresh-test")
	require.NoError(t, err)
	refresh := func(token string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/user/auth/refresh", nil)
		c.Request.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: token})
		RefreshAuth(c)
		return recorder
	}
	db := model.DB
	func() {
		defer func() { model.DB = db }()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		model.DB = db.WithContext(ctx)
		failed := refresh(bundle.RefreshToken)
		require.Equal(t, http.StatusInternalServerError, failed.Code)
		require.Empty(t, failed.Header().Values("Set-Cookie"))
		require.Contains(t, failed.Body.String(), "AUTH_INTERNAL_ERROR")
		require.NotContains(t, failed.Body.String(), "context canceled")
		require.NotContains(t, failed.Body.String(), "access_token")
		_, profile, err := service.ValidateRefreshLoginSession(bundle.RefreshToken)
		require.Nil(t, profile)
		require.EqualError(t, err, "refresh session storage is temporarily unavailable")
		status, code := service.AuthSessionErrorCode(err)
		require.Equal(t, http.StatusInternalServerError, status)
		require.Equal(t, "AUTH_INTERNAL_ERROR", code)
	}()
	identity, _, err := service.ValidateRefreshLoginSession(bundle.RefreshToken)
	require.NoError(t, err)
	require.Equal(t, user.Id, identity.UserID)
	missing := refresh("00000000-0000-4000-8000-000000000000.synthetic")
	require.Equal(t, http.StatusUnauthorized, missing.Code)
	require.Contains(t, missing.Body.String(), "AUTH_UNAUTHORIZED")
	require.NotEmpty(t, missing.Header().Values("Set-Cookie"))
}
