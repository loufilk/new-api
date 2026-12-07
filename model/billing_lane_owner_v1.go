package model

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"regexp"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// These primitives are deliberately never called by ordinary billing. The
// reviewed stage-one schema seals both new grants and new lane owners. Nothing
// here can reserve, dispatch, settle, credit or change funding allocation.
const billingLaneV1Source = "lane_paid_v1"

var errBillingLaneV1Owner = errors.New("unavailable or incompatible lane billing owner")
var billingLaneV1ID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var billingLaneV1Fingerprint = regexp.MustCompile(`^[a-f0-9]{64}$`)

type billingLaneV1Binding struct {
	LaneID     string `gorm:"column:lane_id"`
	Epoch      int64  `gorm:"column:funding_epoch"`
	Generation int64  `gorm:"column:holder_generation"`
	UserID     int    `gorm:"column:user_id"`
	TokenID    int    `gorm:"column:token_id"`
	// This is an identity digest, not a Key, and must not be logged.
	TokenFingerprint string
	// Frozen authorization revisions, never refreshed during a grant.
	TokenRevision   int64
	UserAuthVersion int64
	UserRevision    int64
}

func (b billingLaneV1Binding) valid() bool {
	return billingLaneV1ID.MatchString(b.LaneID) && b.Epoch > 0 && b.Generation > 0 &&
		b.UserID > 0 && b.TokenID > 0 && b.TokenRevision > 0 && b.UserAuthVersion > 0 && b.UserRevision > 0 &&
		billingLaneV1Fingerprint.MatchString(b.TokenFingerprint)
}

type billingLaneV1Owner struct {
	BillingFinalization
	LaneID          string          `gorm:"column:lane_id_v1" json:"-"`
	Epoch           int64           `gorm:"column:lane_epoch_v1" json:"-"`
	Generation      int64           `gorm:"column:lane_generation_v1" json:"-"`
	TokenRevision   int64           `gorm:"column:lane_token_revision_v1" json:"-"`
	UserAuthVersion int64           `gorm:"column:lane_user_auth_version_v1" json:"-"`
	UserRevision    int64           `gorm:"column:lane_user_revision_v1" json:"-"`
	Quote           json.RawMessage `gorm:"column:lane_quote_v1" json:"-"`
}

func (r billingLaneV1Owner) matches(b billingLaneV1Binding) bool {
	if !b.valid() || r.Source != billingLaneV1Source || r.LaneID != b.LaneID ||
		r.Epoch != b.Epoch || r.Generation != b.Generation || r.UserID != b.UserID || r.TokenID != b.TokenID ||
		r.TokenRevision != b.TokenRevision || r.UserAuthVersion != b.UserAuthVersion || r.UserRevision != b.UserRevision ||
		subtle.ConstantTimeCompare([]byte(r.TokenFingerprint), []byte(b.TokenFingerprint)) != 1 ||
		r.SourceHeld < 1 || r.SourceHeld > common.MaxQuota || r.SourceHeld != r.PreConsumed ||
		r.SourceHeld != r.TokenHeld || r.SourceHeld != r.Paid || r.Bonus != 0 || r.Reward != 0 ||
		r.SubscriptionID != 0 || r.SubscriptionPeriod != 0 || r.TaskID != 0 || r.TaskPublicID != "" ||
		r.SettlementRecovery != "" || r.NextRetryAt != 0 || r.SettlementLogRetryAt != 0 ||
		r.ActualQuota < 0 || r.ActualQuota > common.MaxQuota || len(r.Quote) == 0 || len(r.Quote) > 4096 {
		return false
	}
	var quote struct{ Version int }
	if err := common.Unmarshal(r.Quote, &quote); err != nil || (quote.Version != 1 && quote.Version != 2) {
		return false
	}
	switch r.State {
	case "lane_held_v1", "lane_dispatched_v1", "lane_unknown_v1", "lane_refunded_v1":
		return r.ActualQuota == 0
	case "lane_observed_v1", "lane_settled_v1":
		return r.ActualQuota <= r.SourceHeld
	case "lane_review_v1":
		return true
	default:
		return false
	}
}

// lockBillingLaneV1OwnerTx reads the same request primary key ordinary billing
// uses. Call only as the first lock in the caller's explicit PG transaction.
// Do not continue to any funding mutation on a missing or mismatched row;
// finding a matching row is not permission to send upstream or re-debit money.
func lockBillingLaneV1OwnerTx(tx *gorm.DB, requestID string, binding billingLaneV1Binding) (billingLaneV1Owner, error) {
	var r billingLaneV1Owner
	if tx == nil || tx.Config == nil || tx.Statement == nil || tx.Dialector == nil ||
		tx.Dialector.Name() != "postgres" || tx.DryRun || !billingLaneV1ID.MatchString(requestID) || !binding.valid() {
		return r, errBillingLaneV1Owner
	}
	if _, ok := tx.Statement.ConnPool.(gorm.TxCommitter); !ok {
		return r, errBillingLaneV1Owner
	}
	// This primitive validates its own PG transaction; the generic helper keys
	// off the global main DB and may suppress locks for a separate PG handle.
	if err := tx.Session(&gorm.Session{NewDB: true}).Clauses(clause.Locking{Strength: "UPDATE"}).Table("public.billing_finalizations").
		Where("request_id = ?", requestID).Take(&r).Error; err != nil {
		return billingLaneV1Owner{}, err
	}
	if !r.matches(binding) {
		return billingLaneV1Owner{}, errBillingLaneV1Owner
	}
	return r, nil
}
