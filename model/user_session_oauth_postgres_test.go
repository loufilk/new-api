package model

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestUserSessionLongOAuthProviderPostgres(t *testing.T) {
	if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		t.Skip("requires a disposable TEST_MODEL_POSTGRES_DSN")
	}
	tx := DB.Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	require.NoError(t, tx.Exec("CREATE SCHEMA session_method_fixture").Error)
	require.NoError(t, tx.Exec("SET LOCAL search_path TO session_method_fixture").Error)
	require.NoError(t, tx.Exec(`CREATE TABLE user_sessions (
		sid varchar(64) PRIMARY KEY, user_id bigint NOT NULL, version bigint NOT NULL DEFAULT 1,
		user_auth_version bigint NOT NULL, status varchar(16) NOT NULL, refresh_hash char(64) NOT NULL,
		previous_refresh_hash varchar(64), previous_valid_until bigint NOT NULL DEFAULT 0,
		login_method varchar(32) NOT NULL, ip varchar(64), user_agent text, created_at bigint,
		last_active_at bigint NOT NULL, expires_at bigint NOT NULL, revoked_at bigint NOT NULL DEFAULT 0,
		revoked_reason varchar(64))`).Error)
	now := time.Now().Unix()
	legacy := newTestUserSession("legacy", 1, now)
	legacy.LoginMethod = "oauth:" + strings.Repeat("a", 26)
	require.NoError(t, createUserSessionWithTx(tx, legacy))
	filenode := func() int64 {
		var node int64
		require.NoError(t, tx.Raw("SELECT pg_relation_filenode('user_sessions'::regclass)").Row().Scan(&node))
		return node
	}
	before := filenode()
	require.NoError(t, tx.AutoMigrate(&UserSession{}))
	require.Equal(t, before, filenode())
	for _, n := range []int{26, 27, 64} {
		slug := strings.Repeat("a", n-2) + "-1"
		method := "oauth:" + slug
		session := newTestUserSession(fmt.Sprintf("oauth-%d", n), 1, now)
		session.LoginMethod = method
		require.NoError(t, createUserSessionWithTx(tx, session))
		require.Equal(t, method, session.LoginMethod)
		var generic string
		var detail *string
		require.NoError(t, tx.Raw("SELECT login_method, oauth_provider_slug FROM user_sessions WHERE sid = ?", session.SID).Row().Scan(&generic, &detail))
		if n == 26 {
			require.Equal(t, method, generic)
			require.Nil(t, detail)
		} else {
			require.Equal(t, "oauth", generic)
			require.NotNil(t, detail)
			require.Equal(t, slug, *detail)
		}
		var read UserSession
		require.NoError(t, tx.Where("sid = ?", session.SID).First(&read).Error)
		require.Equal(t, method, read.LoginMethod)
		require.Equal(t, method, read.cacheEntry().session().LoginMethod)
	}
	invalid := newTestUserSession("too-long", 1, now)
	invalid.LoginMethod = "oauth:" + strings.Repeat("b", 65)
	require.ErrorIs(t, createUserSessionWithTx(tx, invalid), ErrUserSessionInvalid)
	require.Error(t, validateCustomOAuthSlug(strings.Repeat("a", 26)+"中"))
	require.NoError(t, tx.AutoMigrate(&UserSession{}))
	require.Equal(t, before, filenode())
	var old UserSession
	require.NoError(t, tx.Where("sid = ?", legacy.SID).First(&old).Error)
	require.Equal(t, legacy.LoginMethod, old.LoginMethod)
}
