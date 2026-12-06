package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAuthenticatedFiniteKeyRevisionUsesOnlyTheOriginalBoundPair(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions?revision=7", strings.NewReader(`{"revision":7}`))
	c.Request.Header.Set("X-Key-Revision", "7")
	token := &model.Token{UserId: 21, Id: 34, CacheRevision: 1<<40 + 13}
	require.NoError(t, SetupContextForToken(c, token))
	c.Set("authenticatedFiniteKeyRevisionContextKey", token.CacheRevision)
	revision, ok := authenticatedFiniteKeyRevision(c, 21, 34)
	assert.False(t, ok, "generic setup, client metadata and string keys cannot mint a witness")
	assert.Zero(t, revision)

	// Simulate the exact private post-auth call. This unit fixture does not
	// claim the real middleware/DB/Redis happy path was exercised.
	recordAuthenticatedFiniteKeyRevision(c, token)
	token.CacheRevision++
	revision, ok = authenticatedFiniteKeyRevision(c, 21, 34)
	assert.True(t, ok)
	assert.Equal(t, int64(1<<40+13), revision, "a subsequent in-memory change cannot rewrite the original revision")
	for _, identity := range [][2]int{{22, 34}, {21, 35}, {0, 34}, {21, 0}} {
		revision, ok = authenticatedFiniteKeyRevision(c, identity[0], identity[1])
		assert.False(t, ok)
		assert.Zero(t, revision)
	}
	_, ok = authenticatedFiniteKeyRevision(c.Copy(), 21, 34)
	assert.False(t, ok, "Gin copies are not the active request")
	c.Set("token_id", 35)
	_, ok = authenticatedFiniteKeyRevision(c, 21, 35)
	assert.False(t, ok, "matching a replacement context label must not transfer the witness")
	c.Set("token_id", 34)
	c.Set("token_unlimited_quota", "false")
	_, ok = authenticatedFiniteKeyRevision(c, 21, 34)
	assert.False(t, ok, "a missing or non-boolean finite setting must not imply a valid scope")
	c.Set("token_unlimited_quota", false)
	c.Abort()
	_, ok = authenticatedFiniteKeyRevision(c, 21, 34)
	assert.False(t, ok)
}

func TestAuthenticatedFiniteKeyRevisionIsClearedOnRebindAndBadCandidates(t *testing.T) {
	base := model.Token{UserId: 21, Id: 34, CacheRevision: 13}
	for _, tc := range []struct {
		name  string
		apply func(*testing.T, *gin.Context)
	}{
		{"same pair re-setup", func(t *testing.T, c *gin.Context) { require.NoError(t, SetupContextForToken(c, &base)) }},
		{"failed nil setup", func(t *testing.T, c *gin.Context) { require.Error(t, SetupContextForToken(c, nil)) }},
		{"zero synthetic ID", func(_ *testing.T, c *gin.Context) {
			recordAuthenticatedFiniteKeyRevision(c, &model.Token{UserId: 21, CacheRevision: 13})
		}},
		{"non-positive revision", func(_ *testing.T, c *gin.Context) {
			recordAuthenticatedFiniteKeyRevision(c, &model.Token{UserId: 21, Id: 34, CacheRevision: -1})
		}},
		{"unlimited", func(_ *testing.T, c *gin.Context) {
			recordAuthenticatedFiniteKeyRevision(c, &model.Token{UserId: 21, Id: 34, CacheRevision: 13, UnlimitedQuota: true})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			require.NoError(t, SetupContextForToken(c, &base))
			recordAuthenticatedFiniteKeyRevision(c, &base)
			_, ok := authenticatedFiniteKeyRevision(c, 21, 34)
			require.True(t, ok)
			tc.apply(t, c)
			revision, ok := authenticatedFiniteKeyRevision(c, 21, 34)
			assert.False(t, ok)
			assert.Zero(t, revision)
		})
	}
}

func TestTokenAuthClearsRevisionEvenWhenTheOpeningGuardRejects(t *testing.T) {
	require.NoError(t, i18n.Init())
	// Use the real no-DB fail-closed branch; no driver or query is invoked.
	priorDB := model.DB
	model.DB = nil
	t.Cleanup(func() { model.DB = priorDB })
	base := model.Token{UserId: 21, Id: 34, CacheRevision: 13}
	for _, tc := range []struct {
		name string
		auth gin.HandlerFunc
	}{
		{"ordinary", TokenAuth()},
		{"diagnostic", KeyDiagnosticTokenAuth(func(*gin.Context) (*model.Token, error) {
			assert.Fail(t, "the opening failure must not reach the resolver")
			return nil, nil
		})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(response)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			require.NoError(t, SetupContextForToken(c, &base))
			recordAuthenticatedFiniteKeyRevision(c, &base)
			tc.auth(c)
			assert.True(t, c.IsAborted())
			assert.Equal(t, http.StatusServiceUnavailable, response.Code)
			value, _ := c.Get(authenticatedFiniteKeyRevisionContextKey{})
			assert.Nil(t, value, "old witness really cleared, not just hidden by Abort")
		})
	}
}
