package middleware

import (
	"context"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

// canvasGroupResolver returns the canvas-only groups a request may use when
// proof is valid for tokenKey under the active canvas link secrets.
type canvasGroupResolver func(proof, tokenKey, userGroup string) []string

var resolveCanvasGroups atomic.Pointer[canvasGroupResolver]

// SetCanvasGroupResolver installs the optional module at startup, before serving requests.
func SetCanvasGroupResolver(resolve canvasGroupResolver) {
	if resolve == nil {
		resolveCanvasGroups.Store(nil)
		return
	}
	resolveCanvasGroups.Store(&resolve)
}

// takeCanvasProof removes the canvas link headers before any handler can see
// or forward them and returns the proof.
func takeCanvasProof(c *gin.Context) string {
	proof := c.GetHeader(constant.CanvasLinkProofHeader)
	c.Request.Header.Del(constant.CanvasLinkProofHeader)
	c.Request.Header.Del(constant.CanvasLinkSecretHeader)
	return proof
}

// Plugin handoffs and Responses WebSocket messages run TokenAuth in a fresh Gin
// context. Recheck the active rotation slots and group policy on every admission.
type canvasAdmissionKey struct{}
type canvasAdmission struct {
	tokenID, userID int
	userGroup       string
	proof           string
}

func applyCanvasGroups(c *gin.Context, proof string, token *model.Token, userGroup string) {
	resolve := resolveCanvasGroups.Load()
	if !token.SmartRouting || resolve == nil {
		return
	}
	ctx := c.Request.Context()
	if proof == "" {
		prior, ok := ctx.Value(canvasAdmissionKey{}).(canvasAdmission)
		if !ok || prior.tokenID != token.Id || prior.userID != token.UserId || prior.userGroup != userGroup {
			return
		}
		proof = prior.proof
	}
	var groups []string
	for _, group := range (*resolve)(proof, token.Key, userGroup) {
		if ratio_setting.ContainsGroupRatio(group) && model.IsExclusiveGroup(group) {
			groups = append(groups, group)
		}
	}
	if len(groups) != 0 {
		common.SetContextKey(c, constant.ContextKeyCanvasGroups, groups)
		c.Request = c.Request.WithContext(context.WithValue(ctx, canvasAdmissionKey{}, canvasAdmission{tokenID: token.Id, userID: token.UserId, userGroup: userGroup, proof: proof}))
	}
}
