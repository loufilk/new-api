package model

import "github.com/gin-gonic/gin"

// BeginRequestGroupConfigSnapshot protects a read-only policy calculation
// against local runtime changes. Unlike BeginRequestGroupConfigRead, it defers
// the primary version read until Finish. Callers must discard every calculated
// result on Finish failure and finish before any external side effect, billing,
// upstream work or response. A remote change committed before or during the
// calculation is therefore rejected before its result can be used.
//
// This does not refresh authentication or cache authority across stages. The
// initial admission fence and callers that need an opening primary check keep
// their existing BeginGroupConfigRead / BeginRequestGroupConfigRead contracts.
func BeginRequestGroupConfigSnapshot(c *gin.Context) (*GroupConfigRead, error) {
	guard, err := lockRequestGroupConfigRead(c)
	if err != nil {
		return nil, err
	}
	if guard.locked {
		if err := guard.ctx.Err(); err != nil {
			guard.Close()
			return nil, err
		}
	}
	return guard, nil
}
