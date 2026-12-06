package middleware

import (
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type authenticatedFiniteKeyRevisionContextKey struct{}

// The witness records only the accepted ingress snapshot, not the current
// locked Key row, available quota, or any financial decision. Being finite is
// part of admission to this witness, not a field that another caller can set.
type authenticatedFiniteKeyRevisionWitness struct {
	userID, keyID int
	revision      int64
}

func clearAuthenticatedFiniteKeyRevision(c *gin.Context) {
	if c == nil {
		return
	}
	key := authenticatedFiniteKeyRevisionContextKey{}
	if value, _ := c.Get(key); value != nil {
		c.Set(key, nil)
	}
}

// recordAuthenticatedFiniteKeyRevision is called only after all existing
// ordinary relay TokenAuth checks. SetupContextForToken is not authentication.
func recordAuthenticatedFiniteKeyRevision(c *gin.Context, token *model.Token) {
	if c == nil || c.Request == nil || c.IsAborted() || token == nil || token.UserId <= 0 || token.Id <= 0 || token.CacheRevision <= 0 || token.UnlimitedQuota {
		clearAuthenticatedFiniteKeyRevision(c)
		return
	}
	c.Set(authenticatedFiniteKeyRevisionContextKey{}, authenticatedFiniteKeyRevisionWitness{
		userID: token.UserId, keyID: token.Id, revision: token.CacheRevision,
	})
}

// authenticatedFiniteKeyRevision is intentionally private and has no runtime
// reader. An eventual reader must supply its independently trusted owner/Key
// and compare the original revision to the locked row under its own contract.
func authenticatedFiniteKeyRevision(c *gin.Context, userID, keyID int) (int64, bool) {
	if c == nil || c.Request == nil || c.IsAborted() || userID <= 0 || keyID <= 0 || c.GetInt("id") != userID || c.GetInt("token_id") != keyID {
		return 0, false
	}
	value, _ := c.Get("token_unlimited_quota")
	if unlimited, known := value.(bool); !known || unlimited {
		return 0, false
	}
	value, _ = c.Get(authenticatedFiniteKeyRevisionContextKey{})
	witness, ok := value.(authenticatedFiniteKeyRevisionWitness)
	if !ok || witness.userID != userID || witness.keyID != keyID || witness.revision <= 0 {
		return 0, false
	}
	return witness.revision, true
}
