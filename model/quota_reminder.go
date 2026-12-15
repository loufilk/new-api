package model

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const quotaReminderMarkTTL = 30 * 24 * time.Hour

// quotaReminderMarks stores per-user low-balance reminder marks when Redis is
// disabled.
var quotaReminderMarks sync.Map

func quotaReminderKey(userId int) string {
	return fmt.Sprintf("quota_reminded:%d", userId)
}

// Strict reservations debit users.quota before they become settled spending.
// Their versioned owners and wallet mutations commit together, so add back
// only still-open wallet holds. One statement keeps both reads on the same
// snapshot while another request settles or refunds. Redis admission estimates
// never enter this balance, and terminal owners no longer contribute a hold.
func GetSettledUserQuota(userId int) (int, error) {
	holds := DB.Model(&BillingFinalization{}).Select("COALESCE(SUM(source_held), 0)").
		Where("user_id = ? AND source = ? AND state IN ?", userId, "wallet", []string{
			BillingHeld, BillingDeliveryUnknown, BillingSettlementReview, BillingRefundReady, BillingRefundReview,
		})
	var account User
	err := DB.Select("quota + (?) AS quota", holds).First(&account, userId).Error
	return account.Quota, err
}

// The latch is retained only for non-PostgreSQL and custom funding adapters.
// Ordinary PostgreSQL settlements do not consult, clear or wait for it.
// ClaimWalletQuotaReminder updates the low-balance reminder latch for userId.
// While below is true, only the first call of a drop returns true; calls with
// below false clear the latch so the next drop reminds again. With Redis, all
// nodes share the latch.
func ClaimWalletQuotaReminder(userId int, below bool) (bool, error) {
	if !below {
		return false, ClearWalletQuotaReminder(userId)
	}
	if !common.RedisEnabled || common.RDB == nil {
		_, reminded := quotaReminderMarks.LoadOrStore(userId, struct{}{})
		return !reminded, nil
	}
	return common.RDB.SetNX(context.Background(), quotaReminderKey(userId), 1, quotaReminderMarkTTL).Result()
}

// ClearWalletQuotaReminder clears the low-balance reminder latch for userId.
func ClearWalletQuotaReminder(userId int) error {
	if !common.RedisEnabled || common.RDB == nil {
		quotaReminderMarks.Delete(userId)
		return nil
	}
	return common.RDB.Del(context.Background(), quotaReminderKey(userId)).Err()
}

// rearmWalletQuotaReminderIfRecovered clears a user's reminder latch after a
// credit lifts the wallet balance back to or above the reminder threshold.
// Credits that keep the balance below the threshold leave the latch in place.
func rearmWalletQuotaReminderIfRecovered(userId int) {
	enabled, fallback := common.QuotaReminderSettings()
	if !enabled || userId <= 0 {
		return
	}
	if !common.RedisEnabled || common.RDB == nil {
		if _, marked := quotaReminderMarks.Load(userId); !marked {
			return
		}
	} else {
		exists, err := common.RDB.Exists(context.Background(), quotaReminderKey(userId)).Result()
		if err != nil || exists == 0 {
			return
		}
	}
	balance, err := GetSettledUserQuota(userId)
	if err != nil {
		return
	}
	threshold := float64(fallback)
	if setting, settingErr := GetUserSetting(userId, true); settingErr == nil && setting.QuotaWarningThreshold != 0 {
		threshold = setting.QuotaWarningThreshold
	}
	if float64(balance) >= threshold {
		if err := ClearWalletQuotaReminder(userId); err != nil {
			common.SysLog(common.LogText("failed to clear the quota reminder mark of user %d: %s", userId, err.Error()))
		}
	}
}

// OnSpeedWalletSettlement is the compatibility callback for drivers without a projection.
// The post-commit callback sees the serialized spendable before/after pair,
// which may include retained strict holds during a hot mode handover. Duplicate
// events, failed transactions and subscription charges do not trigger it.
var OnSpeedWalletSettlement func(user User, before int64)

// WalletQuotaDrop is a committed threshold crossing, not a request to sample
// the latest balance. Its owner is the unique newly applied financial receipt.
// Replays, rollbacks, credits and subsequent below-to-below charges emit none.
// No per-user mark exists for another delivery (or an old Redis TTL) to erase.
type WalletQuotaDrop struct {
	UserID  int
	Email   string
	Setting dto.UserSetting
	Balance int
}

// Installed once at startup. The callback must only queue delivery.
var OnWalletQuotaDrop func(WalletQuotaDrop)

func usesWalletQuotaProjection(tx *gorm.DB) bool {
	return tx != nil && tx.Config != nil && tx.Dialector != nil && tx.Dialector.Name() == "postgres"
}

// UsesWalletQuotaProjection distinguishes the transactional PostgreSQL path
// from the compatibility notifier on other database drivers. This remains
// true on PostgreSQL even when the optional projection is disabled: never
// fall back to a stale cache/latch or resample balances after COMMIT.
func UsesWalletQuotaProjection() bool {
	return usesWalletQuotaProjection(DB)
}

// No request-path readiness SQL. Only the serving pool explicitly qualified
// at startup may project. Pool identities, role, search_path and privileges
// must stay homogeneous and stable for the process lifetime.
var walletQuotaProjectionDB atomic.Pointer[gorm.DB]

const walletQuotaReadinessSQL = `
WITH required(rel, names) AS (VALUES
	(pg_catalog.to_regclass('users'), ARRAY['id','quota','setting','email','deleted_at']),
	(pg_catalog.to_regclass('billing_finalizations'), ARRAY['user_id','source','state','source_held'])
)
SELECT COALESCE(bool_and(
	COALESCE(pg_catalog.has_column_privilege(rel, col, 'SELECT'), false)
	AND NOT COALESCE(pg_catalog.row_security_active(rel), true)
), false)
FROM required CROSS JOIN LATERAL pg_catalog.unnest(names) AS needed(col)`

// ConfigureWalletQuotaProjection is called once per serving process, before
// normal or recovery writers. A denied or uncertain read disables reminders
// only, until restart. No grants, customer rows, or transaction retries.
func ConfigureWalletQuotaProjection(ctx context.Context) bool {
	walletQuotaProjectionDB.Store(nil)
	db := DB
	if !usesWalletQuotaProjection(db) {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	pool, err := db.DB()
	var ready bool
	if err == nil {
		err = pool.QueryRowContext(ctx, walletQuotaReadinessSQL).Scan(&ready)
	}
	if err != nil || !ready || ctx.Err() != nil {
		common.SysError("PostgreSQL wallet reminders disabled for this process: verify serving role read access, schema and row visibility, then restart")
		return false
	}
	walletQuotaProjectionDB.Store(db)
	return true
}

// WalletQuotaPolicy is captured before acquiring the wallet or owner lock.
// A hot change takes effect on the next attempt, not halfway through a SELECT,
// a write, or the callback after COMMIT. Callbacks are installed at startup.
type WalletQuotaPolicy struct {
	fallback float64
	notify   func(WalletQuotaDrop)
	legacy   func(User, int64)
}

func SnapshotWalletQuotaPolicy() WalletQuotaPolicy {
	enabled, threshold := common.QuotaReminderSettings()
	if !enabled || DB == nil {
		return WalletQuotaPolicy{}
	}
	if !usesWalletQuotaProjection(DB) {
		return WalletQuotaPolicy{legacy: OnSpeedWalletSettlement}
	}
	if walletQuotaProjectionDB.Load() != DB {
		return WalletQuotaPolicy{}
	}
	return WalletQuotaPolicy{fallback: float64(threshold), notify: OnWalletQuotaDrop}
}

// Use the locked user's settings, not a possibly stale request/cache. A credit
// needs no callback: the next serialized debit observes the recovered balance.
// Before the lower-bound check, only spendable quota is known: open holds are
// non-negative. Above that bound use the original UPDATE, with no subquery.
type walletQuotaWindow struct {
	policy    WalletQuotaPolicy
	drop      WalletQuotaDrop
	threshold float64
	projected string
	closed    int64
	spent     int64
}

func (w *walletQuotaWindow) prepare(user *User, minSpendable, spent, closed int64) {
	*w = walletQuotaWindow{policy: w.policy, spent: spent}
	var setting dto.UserSetting
	if w.policy.notify == nil || user == nil || user.Id <= 0 || user.DeletedAt.Valid ||
		user.Setting != "" && common.Unmarshal([]byte(user.Setting), &setting) != nil ||
		setting.QuotaWarningEnabled != nil && !*setting.QuotaWarningEnabled {
		return
	}
	threshold := setting.QuotaWarningThreshold
	if threshold == 0 {
		threshold = w.policy.fallback
	}
	if float64(minSpendable) >= threshold {
		return
	}
	*w = walletQuotaWindow{
		policy:    w.policy,
		drop:      WalletQuotaDrop{UserID: user.Id, Email: user.Email, Setting: setting},
		threshold: threshold, spent: spent, closed: closed,
	}
}

func (w *walletQuotaWindow) observeOwner(user *User, r *BillingFinalization, actual int) {
	delta := int64(actual) - int64(r.PreConsumed)
	// Only the source hold was in this projection. A token hold can differ.
	w.prepare(user, int64(user.Quota)-delta, int64(r.SourceHeld)+delta, int64(r.SourceHeld))
}

// Only attach the projection to a statement AFTER acquiring the user lock.
// At READ COMMITTED the earlier SELECT FOR UPDATE may have waited on a writer,
// in which case its pre-wait snapshot of other tables would be stale. The
// aggregate never locks additional owners. SUM(bigint) is numeric; project text so even an
// out-of-range historical aggregate cannot abort a financial write on scan.
const walletOpenHoldsSQL = `(SELECT COALESCE(SUM(f.source_held),0)
	FROM billing_finalizations AS f
	WHERE f.user_id = users.id AND f.source = 'wallet'
	AND f.state IN ('` + BillingHeld + `','` + BillingDeliveryUnknown + `','` +
	BillingSettlementReview + `','` + BillingRefundReady + `','` + BillingRefundReview + `'))`

// A parameterized RETURNING expression keeps the one-user batch projection
// uncorrelated (one InitPlan, not a per-owner history scan). No IDs enter SQL.
type walletQuotaReturning struct{ clause.Expr }

func (walletQuotaReturning) Name() string                   { return "RETURNING" }
func (r walletQuotaReturning) MergeClause(c *clause.Clause) { c.Expression = r.Expr }

func returnWalletQuota(sql string, args ...any) walletQuotaReturning {
	return walletQuotaReturning{clause.Expr{SQL: sql + " AS reminder_quota", Vars: args}}
}

// The projection is deliberately not a field of User or BillingFinalization:
// the private scan targets below must not affect migration, JSON or receipts.
func (w *walletQuotaWindow) updateWallet(tx *gorm.DB, updates map[string]any) *gorm.DB {
	if w == nil || w.drop.UserID == 0 {
		return tx.Updates(updates)
	}
	var row struct {
		User
		ReminderQuota string `gorm:"->"`
	}
	result := tx.Table("users").Model(&row).
		Clauses(returnWalletQuota("(users.quota + " + walletOpenHoldsSQL + ")::text")).Updates(updates)
	w.projected = row.ReminderQuota
	return result
}

// A nested SELECT in RETURNING sees the pre-statement owner states, while
// users.quota already includes this transaction's preceding wallet writes.
// Subtract only the holds closed by this very statement, once per fresh owner.
func (w *walletQuotaWindow) updateOwners(tx *gorm.DB, owner *BillingFinalization, updates map[string]any) *gorm.DB {
	if w.drop.UserID == 0 {
		return tx.Model(owner).Updates(updates)
	}
	if owner.RequestID != "" {
		tx = tx.Where("request_id = ?", owner.RequestID)
	}
	type ownerQuota struct {
		BillingFinalization
		ReminderQuota string `gorm:"->"`
	}
	rows := make([]ownerQuota, 0, 1)
	result := tx.Table("billing_finalizations").Model(&rows).
		Clauses(returnWalletQuota("(SELECT (users.quota + "+walletOpenHoldsSQL+")::text FROM users WHERE users.id = ?)", w.drop.UserID)).Updates(updates)
	if len(rows) > 0 {
		w.projected = rows[0].ReminderQuota
	}
	return result
}

// This is called only after an acknowledged COMMIT. Strict batches only
// consume quota; speed batches may also contain refunds. Replay their actual
// newly applied wallet entries in ledger order, never duplicate/subscription
// entries, to preserve a refund followed by another drop in the same batch.
func (w *walletQuotaWindow) publish(events []SpeedBillingEvent) {
	if w == nil || w.drop.UserID == 0 || w.policy.notify == nil {
		return
	}
	value, err := strconv.ParseInt(w.projected, 10, 64)
	if err != nil {
		common.SysError(fmt.Sprintf("wallet quota projection unavailable: user=%d", w.drop.UserID))
		return
	}
	after := value - w.closed
	before := after + w.spent
	emit := func(next int64) {
		if float64(before) >= w.threshold && float64(next) < w.threshold {
			drop := w.drop
			drop.Balance = int(next)
			w.policy.notify(drop)
		}
		before = next
	}
	if len(events) == 0 {
		emit(after)
		return
	}
	for _, event := range events {
		if event.FundingSource == "wallet" {
			emit(before - int64(event.Quota))
		}
	}
}

// CollectWalletQuotaDrop is for legacy standalone charges without a v2 owner.
// Recreate the observer for each SQL attempt. Only call its returned publisher
// after a newly applied and acknowledged COMMIT. Reserved and recovered charges
// already publish at the terminal owner and must not call this helper.
func (e *LedgerEntry) CollectWalletQuotaDrop(actual int) func() {
	return SnapshotWalletQuotaPolicy().Collect(e, actual)
}

// Collect binds a pre-transaction policy to one direct ledger attempt. Clear
// any previous collector even when this retry is disabled or has no charge.
func (p WalletQuotaPolicy) Collect(e *LedgerEntry, actual int) func() {
	if e == nil {
		return nil
	}
	e.reminder = nil
	if actual <= 0 || p.notify == nil {
		return nil
	}
	w := &walletQuotaWindow{policy: p, spent: int64(actual)}
	e.reminder = w
	return func() { w.publish(nil) }
}
