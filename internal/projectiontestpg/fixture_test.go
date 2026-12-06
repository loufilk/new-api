package projectiontestpg

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Pure parser allowlist checks only. No connection, exploit or remote endpoint.
func TestProjectionFixtureExactConfigAllowlist(t *testing.T) {
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "PG") {
			t.Setenv(key, "")
		}
	}
	for _, key := range []string{"SQL_DSN", "LOG_SQL_DSN", "REDIS_CONN_STRING", "TEST_MODEL_MYSQL_DSN", "TEST_LANE_OUTER_COMMIT"} {
		t.Setenv(key, "")
	}
	t.Setenv(OptInEnv, OptInValue)
	safe := "postgresql://newapi_projection_fixture_user:synthetic@127.0.0.1:55432/newapi_projection_fixture_db?sslmode=disable"
	cfg, err := Config(safe)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", cfg.Host)
	require.EqualValues(t, 55432, cfg.Port)
	require.Equal(t, "newapi_projection_fixture_db", cfg.Database)
	require.Equal(t, "newapi_projection_fixture_user", cfg.User)
	require.Empty(t, cfg.Fallbacks)
	require.Nil(t, cfg.TLSConfig)
	for _, raw := range []string{
		strings.Replace(safe, ":55432", "", 1),
		strings.Replace(safe, "127.0.0.1", "localhost", 1),
		strings.Replace(safe, "newapi_projection_fixture_db", "other", 1),
		strings.Replace(safe, "sslmode=disable", "sslmode=prefer", 1),
		safe + "&application_name=synthetic", safe + "&host=127.0.0.1", safe + "&port=55432", safe + "&service=synthetic",
	} {
		config, err := Config(raw)
		require.ErrorIs(t, err, ErrRefused)
		require.Nil(t, config)
	}
	t.Setenv(OptInEnv, "")
	_, err = Config(safe)
	require.ErrorIs(t, err, ErrRefused)
	t.Setenv(OptInEnv, OptInValue)
	t.Setenv("PGSERVICE", "synthetic")
	_, err = Config(safe)
	require.ErrorIs(t, err, ErrRefused)
}
