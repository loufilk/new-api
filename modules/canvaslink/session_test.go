package canvaslink

import (
	"net"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBrowserSessionReadsRefreshVerifierFromPrimaryWhenRedisOmitsIt(t *testing.T) {
	f := newLinkFixture(t, enabledEnv())
	previousRedis, previousRDB := common.RedisEnabled, common.RDB
	redisDSN := os.Getenv("TEST_AUTH_REDIS_DSN")
	if redisDSN == "" {
		t.Skip("requires disposable Redis TEST_AUTH_REDIS_DSN")
	}
	options, err := redis.ParseURL(redisDSN)
	require.NoError(t, err)
	host, port, err := net.SplitHostPort(options.Addr)
	require.NoError(t, err)
	ip := net.ParseIP(host)
	require.True(t, ip != nil && ip.IsLoopback() && port != "6379", "Redis must be an isolated loopback fixture")
	client := redis.NewClient(options)
	require.NoError(t, client.Ping(t.Context()).Err())
	common.RedisEnabled, common.RDB = true, client
	t.Cleanup(func() {
		common.RedisEnabled, common.RDB = previousRedis, previousRDB
		require.NoError(t, client.Close())
	})
	sid, _, ok := strings.Cut(f.refresh, ".")
	require.True(t, ok)
	_, err = model.GetUserSessionCached(sid)
	require.NoError(t, err)
	cached, err := model.GetUserSessionCached(sid)
	require.NoError(t, err)
	assert.Empty(t, cached.RefreshHash, "Redis deliberately excludes the verifier")
	identity, _, err := service.ValidateRefreshLoginSession(f.refresh)
	require.NoError(t, err)
	assert.Equal(t, f.user.Id, identity.UserID)
	_, _, err = service.ValidateRefreshLoginSession(sid + ".wrong-secret")
	assert.ErrorIs(t, err, service.ErrRefreshTokenInvalid)

	// Even a stale active Redis entry cannot bypass authoritative revocation
	// when its refresh verifier is fetched from the primary database.
	require.NoError(t, f.db.Model(&model.UserSession{}).Where("sid = ?", sid).
		Updates(map[string]any{"status": model.UserSessionStatusRevoked, "revoked_at": common.GetTimestamp()}).Error)
	_, _, err = service.ValidateRefreshLoginSession(f.refresh)
	assert.ErrorIs(t, err, service.ErrLoginSessionRevoked)
}
