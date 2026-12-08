package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/internal/outputreservationscope"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/gin-gonic/gin"
)

type textOutputReservationTargets struct {
	scope          outputreservationscope.Scope
	conflictLogged sync.Once
}

var textOutputReservationTargetConfig atomic.Pointer[textOutputReservationTargets]

const textOutputReservationIngressKey = "service.text_output_reservation_ingress"

var (
	errTextOutputReservationIngressIdentity = errors.New("text output reservation requires a registered authenticated token ingress")
	errTextOutputReservationIngressMissing  = errors.New("text output reservation ingress decision is missing")
	errTextOutputReservationIngressConflict = errors.New("text output reservation ingress decision does not match the request")
	errTextOutputReservationIngressMode     = errors.New("text output reservation ingress mode is invalid")
	errTextOutputReservationIngressPlugins  = errors.New("scoped text output reservation cannot admit enabled request plugins")
)

type textOutputReservationIngressBinding struct {
	format   types.RelayFormat
	endpoint outputreservationscope.Endpoint
	ownerID  int
	tokenID  int
}

type textOutputReservationIngressContextKey struct{}

// Keep the marker nonzero-sized so distinct live requests have distinct
// pointer identities even when their authenticated route and Key are equal.
type textOutputReservationIngressLineage struct{ _ byte }

type textOutputReservationIngressDecision struct {
	binding                 textOutputReservationIngressBinding
	lineage                 *textOutputReservationIngressLineage
	mode                    string
	scoped                  bool
	requestPluginsKnown     bool
	anyRequestPluginEnabled bool
}

// PinTextOutputReservationIngress snapshots a prospective scoped policy at the
// exact registered POST ingress. It is intentionally not wired to any route or
// startup setting. A future caller must run after TokenAuth, before request
// hooks or other work can begin. Subsequent wrappers must derive from the
// pinned request context; replacing it with an unrelated context is invalid.
// Do not call it concurrently on the same Gin context. Store nonselection too:
// a configuration change is not a reason to reinterpret this request later.
// Repeating the same pin is idempotent.
func PinTextOutputReservationIngress(c *gin.Context, format types.RelayFormat) (mode string, scoped bool, err error) {
	if common.GinRequestBillingMode(c).IsSpeed() {
		return "off", false, nil
	}
	binding, err := bindTextOutputReservationIngress(c, format)
	if err != nil {
		return "", false, err
	}
	lineageValue := c.Request.Context().Value(textOutputReservationIngressContextKey{})
	if raw, exists := c.Get(textOutputReservationIngressKey); exists {
		return resolveTextOutputReservationIngress(raw, binding, lineageValue)
	}
	if lineageValue != nil {
		return "", false, errTextOutputReservationIngressConflict
	}

	// GlobalConfig.Update and LoadFromDB publish request-plugin Instances under
	// this manager lock, including their final reflect.Set. The Instances
	// decoder's own lock alone does not cover that publication. In the same
	// snapshot as mode/targets, retain only whether ANY instance is enabled;
	// never resolve plugins or copy their names, scopes, or secret-bearing config.
	// GetQuotaSetting/GetInstances do not acquire the manager lock again.
	var targets *textOutputReservationTargets
	var anyRequestPluginEnabled bool
	snapshot := config.Snapshot(config.GlobalConfig, operation_setting.GetQuotaSetting(), func(q *operation_setting.QuotaSetting) operation_setting.QuotaSetting {
		targets = textOutputReservationTargetConfig.Load()
		instances := request_plugin_setting.GetInstances()
		for index := range instances {
			if instances[index].Enabled {
				anyRequestPluginEnabled = true
				break
			}
		}
		return operation_setting.QuotaSetting{OutputReserveMode: q.OutputReserveMode}
	})
	mode = snapshot.OutputReserveMode
	if targets != nil && (mode == "" || mode == "off") {
		mode, scoped = targets.scope.Select(mode, binding.ownerID, binding.endpoint)
	}
	lineage := new(textOutputReservationIngressLineage)
	decision := textOutputReservationIngressDecision{
		binding: binding, lineage: lineage, mode: mode, scoped: scoped,
		requestPluginsKnown: true, anyRequestPluginEnabled: anyRequestPluginEnabled,
	}
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), textOutputReservationIngressContextKey{}, lineage))
	c.Set(textOutputReservationIngressKey, decision)
	// Preserve even a rejected exact-route mode snapshot. A second attempt to
	// pin after the mode changes cannot turn this same request into admission.
	return resolveTextOutputReservationIngress(decision, binding, lineage)
}

// PinnedTextOutputReservationIngress reads the immutable decision, never
// current configuration. Later billing/sender callers must pass the owner and
// token ID of the actual relay info; pre-relay callers pass the authenticated
// context values. A derived context (e.g. reply cancellation) preserves the
// lineage marker, but an unrelated context does not.
// An error is a rejection (including a missing pin), not a legacy fallback.
func PinnedTextOutputReservationIngress(c *gin.Context, format types.RelayFormat, expectedOwnerID, expectedTokenID int) (mode string, scoped bool, err error) {
	if common.GinRequestBillingMode(c).IsSpeed() {
		return "off", false, nil
	}
	binding, err := bindTextOutputReservationIngress(c, format)
	if err != nil {
		return "", false, err
	}
	if expectedOwnerID != binding.ownerID || expectedTokenID != binding.tokenID {
		return "", false, errTextOutputReservationIngressConflict
	}
	raw, exists := c.Get(textOutputReservationIngressKey)
	lineage := c.Request.Context().Value(textOutputReservationIngressContextKey{})
	if !exists {
		if lineage != nil {
			return "", false, errTextOutputReservationIngressConflict
		}
		return "", false, errTextOutputReservationIngressMissing
	}
	return resolveTextOutputReservationIngress(raw, binding, lineage)
}

// PinnedTextOutputReservationRequestPluginGate validates the original request,
// registered route, owner, Key and context lineage before reading its frozen
// plugin decision. True is bound negative-plan evidence for this scoped request
// only, not a transferable permission to skip hooks or send upstream. False
// leaves the ordinary plugin path unchanged. Any error must reject, not fall
// back to that path. An enabled instance (including unresolved plugins and
// instances scoped elsewhere) rejects selection instead of bypassing moderation.
//
// This seam is intentionally uncalled. Future integration must consume the
// same negative plan for this logical request and MUST NOT construct a new live
// plan after it, or reinterpret a configuration update as admission. It does
// not certify the absence of other hooks, fetches or billable sends.
func PinnedTextOutputReservationRequestPluginGate(c *gin.Context, format types.RelayFormat, expectedOwnerID, expectedTokenID int) (bool, error) {
	_, scoped, err := PinnedTextOutputReservationIngress(c, format, expectedOwnerID, expectedTokenID)
	if err != nil {
		return false, err
	}
	return scoped, nil
}

func bindTextOutputReservationIngress(c *gin.Context, format types.RelayFormat) (textOutputReservationIngressBinding, error) {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return textOutputReservationIngressBinding{}, errTextOutputReservationIngressIdentity
	}
	endpoint := outputreservationscope.EndpointForIngress(c.Request.Method, c.FullPath(), format)
	ownerID := common.GetContextKeyInt(c, constant.ContextKeyUserId)
	tokenID := common.GetContextKeyInt(c, constant.ContextKeyTokenId) // Set by SetupContextForToken, not request metadata.
	if endpoint == "" || ownerID <= 0 || tokenID <= 0 {
		return textOutputReservationIngressBinding{}, errTextOutputReservationIngressIdentity
	}
	return textOutputReservationIngressBinding{
		format: format, endpoint: endpoint, ownerID: ownerID, tokenID: tokenID,
	}, nil
}

func resolveTextOutputReservationIngress(raw any, binding textOutputReservationIngressBinding, lineageValue any) (string, bool, error) {
	decision, ok := raw.(textOutputReservationIngressDecision)
	lineage, lineageOK := lineageValue.(*textOutputReservationIngressLineage)
	if !ok || !lineageOK || lineage == nil || decision.lineage != lineage ||
		decision.binding != binding || !decision.requestPluginsKnown ||
		decision.scoped && decision.mode != "enforce" {
		return "", false, errTextOutputReservationIngressConflict
	}
	switch decision.mode {
	case "", "off", "observe", "enforce":
		if decision.scoped && decision.anyRequestPluginEnabled {
			return "", false, errTextOutputReservationIngressPlugins
		}
		return decision.mode, decision.scoped, nil
	default:
		return "", false, errTextOutputReservationIngressMode
	}
}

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
