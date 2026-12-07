package model

import (
	"crypto/subtle"
	"errors"
	"net"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Source seal, not an environment flag. No public endpoint can enable this.
// Removing it requires the completed owner/funding/recovery adapters, old-writer
// fencing and a real PG acceptance. The ordinary path performs no lane reads.
const billingLaneV1CredentialIntegration = false

var ErrBillingLaneDrainRequired = errors.New("lane budget must be stopped, reconciled and drained before this change")

// This is only a budget eligibility check for an explicitly lane-owned request.
// It NEVER replaces TokenAuth, group entitlements, model routing, request limits,
// the frozen quote, or the locked one-shot owner dispatch transition. In
// particular, this value must not be added to Token.RemainQuota or exposed to
// ValidateUserTokenQuota: that would let ordinary billing spend escrow twice.
// Inputs must be current authoritative snapshots, not browser/Redis claims.
type billingLaneV1KeyRequest struct {
	Source         string
	Model          string
	Group          string
	ClientIP       string
	KeyFingerprint string
}

// This proof belongs to the transaction that loaded it, not to a request or
// Redis cache. It is a group-policy fence, not price or routing authority.
type billingLaneV1GroupAuthority struct {
	version         int64
	runtimeBaseline bool
}

// Acquire before any original owner/User/Key/grant row locks. Ordinary group
// writers take the same namespace lock exclusively. The version row is also
// read FOR SHARE so a transaction with an older snapshot cannot validate an
// already-updated row. Admission releases it at COMMIT; the separately sealed
// final-dispatch attempt retains it across its bounded transport callback.
func lockBillingLaneV1GroupAuthorityTx(tx *gorm.DB) (billingLaneV1GroupAuthority, error) {
	return lockBillingLaneV1GroupVersionTx(tx, false)
}

// A fresh installation has no GroupConfigVersion option and therefore uses
// version zero. Only the independently qualified runtime can accept that
// baseline. The original sealed fixture continues to require a positive row.
func lockBillingLaneV1GroupAuthorityForCapabilityTx(tx *gorm.DB, cap billingLaneV1LabCapability) (billingLaneV1GroupAuthority, error) {
	if cap.runtime == nil {
		return lockBillingLaneV1GroupAuthorityTx(tx)
	}
	if !cap.runtime.valid() {
		return billingLaneV1GroupAuthority{}, ErrGroupConfigChanged
	}
	return lockBillingLaneV1GroupVersionTx(tx, true)
}

func lockBillingLaneV1GroupVersionTx(tx *gorm.DB, runtimeBaseline bool) (billingLaneV1GroupAuthority, error) {
	if _, err := billingLaneV1GuardDB(tx); err != nil {
		return billingLaneV1GroupAuthority{}, err
	}
	clean := tx.Session(&gorm.Session{NewDB: true})
	if err := clean.Exec("SELECT pg_advisory_xact_lock_shared(?)", groupNamespaceAdvisoryLockID).Error; err != nil {
		return billingLaneV1GroupAuthority{}, err
	}
	var option Option
	err := clean.Table("public.options").Clauses(clause.Locking{Strength: "SHARE"}).
		Select("value").Where(`"key" = ?`, groupConfigVersionOptionKey).Take(&option).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if runtimeBaseline {
			return billingLaneV1GroupAuthority{runtimeBaseline: true}, nil
		}
		return billingLaneV1GroupAuthority{}, ErrGroupConfigChanged
	}
	if err != nil {
		return billingLaneV1GroupAuthority{}, err
	}
	version, err := strconv.ParseInt(option.Value, 10, 64)
	if err != nil || version < 0 || version == 0 && !runtimeBaseline || strconv.FormatInt(version, 10) != option.Value {
		return billingLaneV1GroupAuthority{}, ErrGroupConfigChanged
	}
	return billingLaneV1GroupAuthority{version: version, runtimeBaseline: runtimeBaseline}, nil
}

// Before admission/first dispatch, check the frozen route in the original
// owner quote. Never use this fence when observing, settling, or refunding an
// existing owner: a later configuration edit cannot transfer accounting.
// Eligibility past this check still requires actual group entitlement and the
// independently frozen price. Old/nonparticipating writers still need fencing.
func (a billingLaneV1GroupAuthority) checkFrozenQuote(owner billingLaneV1Owner, binding billingLaneV1Binding, group, model string) error {
	if a.version < 0 || a.version == 0 && !a.runtimeBaseline || !owner.matches(binding) {
		return ErrGroupConfigChanged
	}
	var frozen struct {
		Version            int    `json:"version"`
		Group              string `json:"group"`
		Model              string `json:"model"`
		GroupConfigVersion *int64 `json:"group_config_version"`
	}
	if err := common.Unmarshal(owner.Quote, &frozen); err != nil ||
		frozen.GroupConfigVersion == nil || *frozen.GroupConfigVersion != a.version || a.version == 0 && frozen.Version != 2 || frozen.Group == "" || frozen.Model == "" ||
		frozen.Group != group || frozen.Model != model {
		return ErrGroupConfigChanged
	}
	return nil
}

func billingLaneV1CurrentKeyBudget(user User, token Token, g billingLaneV1Grant, owner billingLaneV1Owner, authority billingLaneV1GroupAuthority, request billingLaneV1KeyRequest, databaseNow int64) (int, error) {
	if err := billingLaneV1CheckKeyAuthority(user, token, g, owner, authority, request, databaseNow); err != nil {
		return 0, err
	}
	budget := min(g.PaidAvailable, g.KeyAvailable)
	if budget <= 0 {
		return 0, ErrTokenInvalid
	}
	return budget, nil
}

// Use only for the first dispatch on an already locked owner and grant. The
// reservation can have consumed the last available unit on either side. Do
// not require additional free budget, create a second hold, or recheck this
// fence during replay, reconciliation, or settlement.
func billingLaneV1AuthorizeDispatch(user User, token Token, g billingLaneV1Grant, owner billingLaneV1Owner, authority billingLaneV1GroupAuthority, request billingLaneV1KeyRequest, databaseNow int64) error {
	if owner.State != "lane_held_v1" || owner.SourceHeld <= 0 || g.Held < owner.SourceHeld || g.OpenRequests < 1 {
		return errBillingLaneV1Owner
	}
	return billingLaneV1CheckKeyAuthority(user, token, g, owner, authority, request, databaseNow)
}

func billingLaneV1CheckKeyAuthority(user User, token Token, g billingLaneV1Grant, owner billingLaneV1Owner, authority billingLaneV1GroupAuthority, request billingLaneV1KeyRequest, databaseNow int64) error {
	b := g.Binding
	if request.Source != billingLaneV1Source || !g.liveAt(databaseNow) ||
		user.Id != b.UserID || user.DeletedAt.Valid || user.Status != common.UserStatusEnabled ||
		user.AuthVersion != b.UserAuthVersion || user.CacheRevision != b.UserRevision ||
		token.Id != b.TokenID || token.UserId != b.UserID || token.DeletedAt.Valid ||
		token.Status != common.TokenStatusEnabled || token.CacheRevision != b.TokenRevision ||
		token.UnlimitedQuota || token.ExpiredTime != -1 && token.ExpiredTime <= databaseNow ||
		token.RemainQuota < 0 || token.SmartRouting || token.Group == "" || token.Group == "auto" ||
		token.CrossGroupRetry || strings.TrimSpace(token.AutoGroups) != "" ||
		request.Group != token.Group || strings.TrimSpace(request.Model) == "" ||
		subtle.ConstantTimeCompare([]byte(BillingTokenFingerprint(token.Key)), []byte(b.TokenFingerprint)) != 1 ||
		subtle.ConstantTimeCompare([]byte(request.KeyFingerprint), []byte(b.TokenFingerprint)) != 1 {
		return ErrTokenInvalid
	}
	if token.ModelLimitsEnabled && !token.GetModelLimitsMap()[request.Model] {
		return ErrTokenInvalid
	}
	if !billingLaneV1IPAllowed(token, request.ClientIP) {
		return ErrTokenInvalid
	}
	return authority.checkFrozenQuote(owner, b, request.Group, request.Model)
}

func billingLaneV1IPAllowed(token Token, clientIP string) bool {
	limits := token.GetIpLimits()
	if len(limits) == 0 {
		return true
	}
	ip := net.ParseIP(clientIP)
	if ip == nil {
		return false
	}
	for _, limit := range limits {
		if allowed := net.ParseIP(limit); allowed != nil && allowed.Equal(ip) {
			return true
		}
		if _, network, err := net.ParseCIDR(limit); err == nil && network.Contains(ip) {
			return true
		}
	}
	return false
}

// Call with the original user or Key already locked. The grant funding path
// must acquire namespace -> user -> Key -> grant; these barriers never acquire
// a user/Key after a grant. Expired/stopped/unknown are NOT drained.
func requireBillingLaneV1UserDrainedTx(tx *gorm.DB, userID int) error {
	if !billingLaneV1CredentialIntegration {
		return nil
	}
	return requireBillingLaneV1DrainedTx(tx, userID, 0)
}

func requireBillingLaneV1TokenDrainedTx(tx *gorm.DB, userID, tokenID int) error {
	if !billingLaneV1CredentialIntegration {
		return nil
	}
	if tokenID <= 0 {
		return errBillingLaneV1Owner
	}
	return requireBillingLaneV1DrainedTx(tx, userID, tokenID)
}

func billingLaneV1GuardDB(tx *gorm.DB) (*gorm.DB, error) {
	if tx == nil || tx.Config == nil || tx.Statement == nil || tx.Dialector == nil ||
		tx.Dialector.Name() != "postgres" || tx.DryRun {
		return nil, errBillingLaneV1Owner
	}
	if _, ok := tx.Statement.ConnPool.(gorm.TxCommitter); !ok {
		return nil, errBillingLaneV1Owner
	}
	return tx.Session(&gorm.Session{NewDB: true}).Table("public.billing_lane_grants_v1"), nil
}

func requireBillingLaneV1DrainedTx(tx *gorm.DB, userID, tokenID int) error {
	if userID <= 0 || tokenID < 0 {
		return errBillingLaneV1Owner
	}
	query, err := billingLaneV1GuardDB(tx)
	if err != nil {
		return err
	}
	query = query.Where("user_id = ? AND phase <> 'drained'", userID)
	if tokenID > 0 {
		query = query.Where("token_id = ?", tokenID)
	}
	// Existence, not lock acquisition: the caller's original user/Key lock
	// serializes funding. Never impose a grant->Key lock order on a later writer.
	var row struct{ LaneID string }
	result := query.Select("lane_id").Limit(1).Find(&row)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 0 {
		return ErrBillingLaneDrainRequired
	}
	return nil
}

// Called only after the namespace lock. Funding must take that same namespace
// lock before creating an epoch. Conservatively freeze group/price mutations
// while escrow exists, until per-group grant bindings are qualified.
func requireBillingLaneV1NamespaceDrainedTx(tx *gorm.DB) error {
	if !billingLaneV1CredentialIntegration {
		return nil
	}
	query, err := billingLaneV1GuardDB(tx)
	if err != nil {
		return err
	}
	var row struct{ LaneID string }
	result := query.Select("lane_id").Where("phase <> 'drained'").Limit(1).Find(&row)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 0 {
		return ErrBillingLaneDrainRequired
	}
	return nil
}

func stopBillingLaneV1TokenGrantsTx(tx *gorm.DB, userID, tokenID int) error {
	if !billingLaneV1CredentialIntegration {
		return nil
	}
	if tokenID <= 0 {
		return errBillingLaneV1Owner
	}
	return stopBillingLaneV1CredentialGrantsTx(tx, userID, tokenID)
}

func stopBillingLaneV1UserGrantsTx(tx *gorm.DB, userID int) error {
	if !billingLaneV1CredentialIntegration {
		return nil
	}
	return stopBillingLaneV1CredentialGrantsTx(tx, userID, 0)
}

// Caller holds original user (all-user revoke) or original Key (Key revoke).
// It must not take another Key lock later in this transaction after this call.
// Original persisted grant bindings, not incremented auth revisions, select
// each grant. Stopping preserves held/unknown, counters and evidence verbatim.
func stopBillingLaneV1CredentialGrantsTx(tx *gorm.DB, userID, tokenID int) error {
	if userID <= 0 || tokenID < 0 {
		return errBillingLaneV1Owner
	}
	query, err := billingLaneV1GuardDB(tx)
	if err != nil {
		return err
	}
	query = query.Where("user_id = ? AND phase <> 'drained'", userID)
	if tokenID > 0 {
		query = query.Where("token_id = ?", tokenID)
	}
	var grants []billingLaneV1Grant
	if err := query.Order("lane_id, funding_epoch").Find(&grants).Error; err != nil {
		return err
	}
	for _, grant := range grants {
		if _, err := stopBillingLaneV1GrantTx(tx, grant.Binding); err != nil {
			return err
		}
	}
	return nil
}

// These wrappers support legacy delete/edit entrypoints which may not yet hold
// the original row. The default-off build adds neither a query nor a lock.
func requireBillingLaneV1TokenDeletionDrainedTx(tx *gorm.DB, userID, tokenID int) error {
	if !billingLaneV1CredentialIntegration {
		return nil
	}
	if _, err := billingLaneV1GuardDB(tx); err != nil {
		return err
	}
	if userID <= 0 || tokenID <= 0 {
		return errBillingLaneV1Owner
	}
	var current Token
	// GuardDB has verified this transaction's PostgreSQL dialect. The global
	// default dialect must not suppress the owner lock on an explicit PG handle.
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "user_id").Where("id = ? AND user_id = ?", tokenID, userID).Take(&current).Error; err != nil {
		return err
	}
	return requireBillingLaneV1DrainedTx(tx, current.UserId, current.Id)
}

func requireBillingLaneV1UserDeletionDrainedTx(tx *gorm.DB, userID int) error {
	if !billingLaneV1CredentialIntegration {
		return nil
	}
	if _, err := billingLaneV1GuardDB(tx); err != nil {
		return err
	}
	if userID <= 0 {
		return errBillingLaneV1Owner
	}
	var current User
	// Keep the user lock authoritative even when the process default dialect
	// differs from this already-validated PostgreSQL transaction.
	if err := tx.Unscoped().Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Take(&current, userID).Error; err != nil {
		return err
	}
	return requireBillingLaneV1DrainedTx(tx, current.Id, 0)
}
