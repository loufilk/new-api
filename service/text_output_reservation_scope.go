package service

import (
	"sync"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/internal/outputreservationscope"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

type textOutputReservationTargets struct {
	scope          outputreservationscope.Scope
	conflictLogged sync.Once
}

var textOutputReservationTargetConfig atomic.Pointer[textOutputReservationTargets]

// ConfigureTextOutputReservationTargets is startup-only. Keep serving policy
// immutable and check the complete config before opening persistent resources.
func ConfigureTextOutputReservationTargets(raw string) error {
	scope, err := outputreservationscope.Parse(raw)
	if err != nil {
		return err
	}
	if raw == "" {
		textOutputReservationTargetConfig.Store(nil)
	} else {
		textOutputReservationTargetConfig.Store(&textOutputReservationTargets{scope: scope})
	}
	return nil
}

// LogTextOutputReservationTargetConflict identifies a dormant startup policy
// after the saved global mode is loaded, without outputting who is targeted.
func LogTextOutputReservationTargetConflict() {
	if cfg := textOutputReservationTargetConfig.Load(); cfg != nil {
		cfg.logConflict(operation_setting.GetQuotaSetting().OutputReserveMode)
	}
}

func (cfg *textOutputReservationTargets) logConflict(mode string) {
	if mode != "" && mode != "off" {
		cfg.conflictLogged.Do(func() {
			common.SysError("scoped text output reservation is inactive while the existing global reservation mode is not off")
		})
	}
}

func selectTextOutputReservationTarget(c *gin.Context, info *relaycommon.RelayInfo, mode string) (string, bool) {
	cfg := textOutputReservationTargetConfig.Load()
	if cfg == nil {
		return mode, false
	}
	// Also report an override applied after startup. Never change the existing
	// global observe/enforce behavior, even for an explicit target.
	cfg.logConflict(mode)
	if mode != "" && mode != "off" || c == nil || c.Request == nil || info == nil {
		return mode, false
	}
	// The registered /v1 routes set this from the validated token's owner in
	// SetupContextForToken; callers cannot supply it in a header or body.
	userID := common.GetContextKeyInt(c, constant.ContextKeyUserId)
	if userID <= 0 || userID != info.UserId {
		return mode, false
	}
	endpoint := outputreservationscope.EndpointForIngress(c.Request.Method, c.FullPath(), info.RelayFormat)
	return cfg.scope.Select(mode, userID, endpoint)
}
