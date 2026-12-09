package model

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrBillingModeGateUnavailable = errors.New("billing mode admission is unavailable")
	ErrBillingModeRequestUnknown  = errors.New("billing request outcome requires reconciliation")
	activeBillingModeGate         atomic.Pointer[billingModeGateRuntime]
)

// BillingModeAccount is a durable boundary, not a wallet balance. GateNonce is
// never replaced automatically: losing Redis must not erase an admitted owner.
// A publishing row has committed its next generation while Redis is still
// closed. Any worker can finish that exact publication after a process exit.
type BillingModeAccount struct {
	UserID          int    `gorm:"primaryKey;autoIncrement:false" json:"user_id"`
	GateNonce       string `gorm:"type:varchar(48);not null" json:"-"`
	EffectiveMode   string `gorm:"type:varchar(16);not null;index" json:"effective_mode"`
	Generation      int64  `gorm:"type:bigint;not null" json:"generation"`
	TargetMode      string `gorm:"type:varchar(16);not null" json:"target_mode"`
	TargetRevision  int64  `gorm:"type:bigint;not null" json:"target_revision"`
	AppliedRevision int64  `gorm:"type:bigint;not null;index" json:"applied_revision"`
	Phase           string `gorm:"type:varchar(24);not null;index" json:"phase"`
	Blocker         string `gorm:"type:varchar(64);not null" json:"blocker,omitempty"`
	TransitionToken string `gorm:"type:varchar(48);not null" json:"-"`
	ActiveRequests  int64  `gorm:"type:bigint;not null" json:"active_requests"`
	PendingEvents   int64  `gorm:"type:bigint;not null" json:"pending_events"`
	UnknownRequests int64  `gorm:"type:bigint;not null" json:"unknown_requests"`
	CreatedAt       int64  `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt       int64  `gorm:"autoUpdateTime;index" json:"updated_at"`
}

// The Redis process identity is durable across application restarts. A new
// Redis primary or restored server needs an explicit reconciliation procedure;
// Configure must not silently bless it, even when its old hashes look valid.
type BillingModeRedisFence struct {
	ID        int    `gorm:"primaryKey;autoIncrement:false"`
	RunID     string `gorm:"type:varchar(40);not null"`
	Namespace string `gorm:"type:varchar(48);not null"`
	CreatedAt int64  `gorm:"autoCreateTime"`
}

type BillingModeGateSummary struct {
	RetainedAccounts int64                      `json:"retained_accounts"`
	Enrolled         int64                      `json:"enrolled"`
	Strict           int64                      `json:"strict"`
	SpeedFirst       int64                      `json:"speed_first"`
	Waiting          int64                      `json:"waiting"`
	Blocked          int64                      `json:"blocked"`
	Ready            bool                       `json:"ready"`
	Reason           string                     `json:"reason,omitempty"`
	Reasons          map[string]int64           `gorm:"-" json:"reasons,omitempty"`
	Accounts         []BillingModeAccountStatus `gorm:"-" json:"accounts,omitempty"`
}

type BillingModeAccountStatus struct {
	UserID          int    `json:"user_id"`
	EffectiveMode   string `json:"effective_mode"`
	TargetMode      string `json:"target_mode"`
	Phase           string `json:"phase"`
	Blocker         string `json:"blocker"`
	ActiveRequests  int64  `json:"active_requests"`
	PendingEvents   int64  `json:"pending_events"`
	UnknownRequests int64  `json:"unknown_requests"`
}

type billingModeGateRuntime struct {
	db               *gorm.DB
	redis            *redis.Client
	runID            string
	namespace        string
	accounts         sync.Map
	cacheGenerations sync.Map
	eventScans       sync.Map
	recoveryCursor   atomic.Int64
	loads            singleflight.Group
}

type billingModeCacheGeneration struct {
	mu         sync.Mutex
	generation int64
}

// A lease covers one HTTP invocation, including its financial handoff. It has
// no expiry. A crashed process or ambiguous write remains visible until an
// operator can establish the original outcome; elapsed time is not evidence.
type BillingModeRequestLease struct {
	runtime  *billingModeGateRuntime
	account  BillingModeAccount
	request  string
	owner    string
	snapshot common.RequestBillingModeSnapshot
	unknown  atomic.Bool
	mu       sync.Mutex
	released bool
}

func (l *BillingModeRequestLease) Snapshot() common.RequestBillingModeSnapshot {
	if l == nil {
		return common.RequestBillingMode(nil)
	}
	return l.snapshot
}

func (l *BillingModeRequestLease) Release(ctx context.Context) error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.unknown.Load() {
		return ErrBillingModeRequestUnknown
	}
	if l.released {
		return nil
	}
	bounded, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	state, err := l.runtime.operate(bounded, l.account, "release", l.request, l.owner, l.snapshot.Mode, l.snapshot.Generation)
	if err != nil {
		return err
	}
	if state.Code != 0 {
		l.unknown.Store(true)
		return ErrBillingModeRequestUnknown
	}
	l.released = true
	return nil
}

// MarkUnknown is sticky in memory BEFORE touching Redis. A Redis timeout must
// not let the middleware's later Release remove the original live member.
// Reasons are deliberately not persisted as caller-provided text.
func (l *BillingModeRequestLease) MarkUnknown(ctx context.Context, _ string) error {
	if l == nil {
		return nil
	}
	l.unknown.Store(true)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released {
		return ErrBillingModeRequestUnknown
	}
	bounded, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := l.runtime.operate(bounded, l.account, "unknown", l.request, l.owner, l.snapshot.Mode, l.snapshot.Generation)
	return err
}

func MigrateBillingModeAccounts(db *gorm.DB) error {
	if db == nil {
		return ErrBillingModeGateUnavailable
	}
	return db.AutoMigrate(&BillingModeRedisFence{}, &BillingModeAccount{}, &BillingModeRetiredGeneration{}, &BillingHistoricalResolution{})
}

func CheckBillingModeAccountsSchema(ctx context.Context, db *gorm.DB) error {
	if db == nil || ctx == nil {
		return ErrBillingModeGateUnavailable
	}
	for _, value := range []any{&BillingModeRedisFence{}, &BillingModeAccount{}, &BillingModeRetiredGeneration{}, &BillingHistoricalResolution{}} {
		statement := &gorm.Statement{DB: db}
		if err := statement.Parse(value); err != nil {
			return err
		}
		rows, err := db.WithContext(ctx).Model(value).Select(statement.Schema.DBNames).Limit(0).Rows()
		if err != nil {
			return fmt.Errorf("%w: billing_mode_schema_not_ready", ErrBillingModeGateUnavailable)
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return nil
}

// ConfigureBillingModeGate performs no DDL. A fixed speed deployment retires
// account handover for new requests while retaining every historical gate row
// and Redis member. Queued speed events and persisted tasks still settle through
// their original receipts. The deployment must stop its old ingress before
// starting this fixed mode; a heartbeat timeout cannot prove that it stopped.
// Fixed strict mode still requires the installed handover protocol.
func ConfigureBillingModeGate(ctx context.Context, enabled bool) error {
	if DB == nil || ctx == nil || ctx.Err() != nil {
		return ErrBillingModeGateUnavailable
	}
	if !enabled {
		if common.SpeedBillingEnabled() && !common.BillingHotSwitchEnabled() {
			// No account enrollment, transition, or liability scan belongs on
			// the global speed path. Historical records remain unchanged.
			activeBillingModeGate.Store(nil)
			return nil
		}
		for _, value := range []any{&BillingModeRedisFence{}, &BillingModeAccount{}, &BillingModeRetiredGeneration{}, &BillingHistoricalResolution{}} {
			if !DB.Migrator().HasTable(value) {
				continue
			}
			var count int64
			if err := DB.WithContext(ctx).Model(value).Limit(1).Count(&count).Error; err != nil {
				return err
			}
			if count != 0 {
				return fmt.Errorf("%w: installed_gate_cannot_be_bypassed", ErrBillingModeGateUnavailable)
			}
		}
		activeBillingModeGate.Store(nil)
		return nil
	}
	if common.SpeedBillingEnabled() || !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		return fmt.Errorf("%w: compatible_strict_postgres_startup_required", ErrBillingModeGateUnavailable)
	}
	if !common.RedisEnabled || common.RDB == nil {
		return fmt.Errorf("%w: shared_redis_required", ErrBillingModeGateUnavailable)
	}
	if err := CheckBillingModeAccountsSchema(ctx, DB); err != nil {
		return err
	}
	runID, err := billingModeRedisIdentity(ctx, common.RDB)
	if err != nil {
		return err
	}
	var fence BillingModeRedisFence
	err = DB.WithContext(ctx).First(&fence, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// Old HTTP speed events have no account gate member. They must finish
		// before this first installation; subsequent events register before XADD.
		cfg := common.SpeedBillingConfigSnapshot()
		for _, stream := range []string{cfg.Stream, cfg.Stream + ":dead"} {
			length, err := common.RDB.XLen(ctx, stream).Result()
			if err != nil || length != 0 {
				return fmt.Errorf("%w: legacy_speed_queue_pending", ErrBillingModeGateUnavailable)
			}
		}
		pending, err := common.RDB.XPending(ctx, cfg.Stream, cfg.Group).Result()
		if err != nil && !strings.Contains(err.Error(), "NOGROUP") || err == nil && pending.Count != 0 {
			return fmt.Errorf("%w: legacy_speed_queue_pending", ErrBillingModeGateUnavailable)
		}
		var cursor uint64
		for {
			keys, next, err := common.RDB.Scan(ctx, cursor, "newapi:speed:hold:*", 256).Result()
			if err != nil || len(keys) != 0 {
				return fmt.Errorf("%w: legacy_speed_holds_pending", ErrBillingModeGateUnavailable)
			}
			if next == 0 {
				break
			}
			cursor = next
		}
		nonce, err := billingModeNonce()
		if err != nil {
			return err
		}
		fence = BillingModeRedisFence{ID: 1, RunID: runID, Namespace: nonce}
		if err := DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&fence).Error; err != nil {
			return err
		}
		if err := DB.WithContext(ctx).First(&fence, 1).Error; err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if fence.RunID != runID || len(fence.Namespace) != 48 {
		return fmt.Errorf("%w: redis_continuity_lost_reconciliation_required", ErrBillingModeGateUnavailable)
	}
	activeBillingModeGate.Store(&billingModeGateRuntime{db: DB, redis: common.RDB, runID: runID, namespace: fence.Namespace})
	return nil
}

func billingModeNonce() (string, error) {
	var value [24]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}

func (r *billingModeGateRuntime) account(ctx context.Context, userID int) (BillingModeAccount, error) {
	if value, ok := r.accounts.Load(userID); ok {
		return value.(BillingModeAccount), nil // Only the immutable nonce is authoritative here.
	}
	value, err, _ := r.loads.Do(fmt.Sprint(userID), func() (any, error) {
		var account BillingModeAccount
		err := r.db.WithContext(ctx).First(&account, userID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			nonce, err := billingModeNonce()
			if err != nil {
				return account, err
			}
			account = BillingModeAccount{UserID: userID, GateNonce: nonce, EffectiveMode: common.BillingModeStrict,
				Generation: 1, TargetMode: common.BillingModeStrict, Phase: "initializing"}
			created := r.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&account)
			if created.Error != nil {
				return account, created.Error
			}
			if created.RowsAffected == 1 {
				// Only the successful creator may initialize Redis. A later caller
				// never recreates a missing hash, including after an interrupted init.
				if _, err := r.operate(ctx, account, "initialize", account.EffectiveMode, account.Generation); err != nil {
					return account, err
				}
				if err := r.db.WithContext(ctx).Model(&account).Update("phase", "active").Error; err != nil {
					return account, err
				}
				account.Phase = "active"
			} else if err := r.db.WithContext(ctx).First(&account, userID).Error; err != nil {
				return account, err
			}
		} else if err != nil {
			return account, err
		}
		control, err := readBillingModeControl(r.db.WithContext(ctx))
		if err != nil {
			return account, err
		}
		if control.RetainStrict && control.TargetMode == common.BillingModeSpeedFirst {
			if err := r.advance(ctx, userID, control, true); err != nil {
				return account, err
			}
		}
		if len(account.GateNonce) != 48 || account.Generation < 1 {
			return account, fmt.Errorf("%w: gate_identity_invalid", ErrBillingModeGateUnavailable)
		}
		r.accounts.Store(userID, account)
		return account, nil
	})
	if err != nil {
		return BillingModeAccount{}, err
	}
	return value.(BillingModeAccount), nil
}

// AcquireBillingModeRequest takes no PostgreSQL lock on a warm request. The
// one-time account enrollment uses PG; each admission then atomically registers
// in Redis and returns its immutable mode/generation. Busy accounts keep their
// current mode. Only the short idle-account publication is retried here.
func AcquireBillingModeRequest(ctx context.Context, userID int, requestID string) (*BillingModeRequestLease, error) {
	r := activeBillingModeGate.Load()
	return r.acquire(ctx, userID, requestID)
}

func (r *billingModeGateRuntime) acquire(ctx context.Context, userID int, requestID string) (*BillingModeRequestLease, error) {
	if r == nil || ctx == nil || ctx.Err() != nil || userID <= 0 || requestID == "" || len(requestID) > 64 {
		return nil, ErrBillingModeGateUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	account, err := r.account(ctx, userID)
	if err != nil {
		return nil, err
	}
	owner, err := billingModeNonce()
	if err != nil {
		return nil, err
	}
	for {
		state, err := r.operate(ctx, account, "register", requestID, owner)
		if err != nil {
			return nil, err
		}
		if state.Code == 0 {
			value, _ := r.cacheGenerations.LoadOrStore(userID, new(billingModeCacheGeneration))
			cache := value.(*billingModeCacheGeneration)
			cache.mu.Lock()
			if cache.generation != state.Generation {
				// Publish the generation only after invalidation. A second new-
				// generation request cannot race ahead with this node's old cache.
				InvalidateSpeedBillingAccount(userID)
				cache.generation = state.Generation
			}
			cache.mu.Unlock()
			return &BillingModeRequestLease{runtime: r, account: account, request: requestID, owner: owner,
				snapshot: common.RequestBillingModeSnapshot{Mode: state.Mode, Generation: state.Generation}}, nil
		}
		if state.Code != 1 {
			return nil, ErrBillingModeGateUnavailable
		}
		timer := time.NewTimer(15 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("%w: switch_in_progress", ErrBillingModeGateUnavailable)
		case <-timer.C:
		}
	}
}

func BillingModeGateStatus(ctx context.Context) (BillingModeGateSummary, error) {
	if activeBillingModeGate.Load() == nil {
		return BillingModeGateSummary{Reason: "admission_gate_not_ready"}, nil
	}
	target, err := GetBillingModeControl(ctx)
	if err != nil {
		return BillingModeGateSummary{}, err
	}
	return BillingModeGateStatusForControl(ctx, target)
}

// BillingModeGateStatusForControl lets one management response use the same
// captured control revision for its target, node ACKs and account progress.
func BillingModeGateStatusForControl(ctx context.Context, target BillingModeControl) (BillingModeGateSummary, error) {
	summary := BillingModeGateSummary{}
	r := activeBillingModeGate.Load()
	if r == nil {
		summary.Reason = "admission_gate_not_ready"
		return summary, nil
	}
	if (target.TargetMode != common.BillingModeStrict && target.TargetMode != common.BillingModeSpeedFirst) || target.Revision < 0 {
		return summary, ErrBillingModeControlInvalid
	}
	if err := r.db.WithContext(ctx).Model(&BillingModeAccount{}).Select(
		"COUNT(*) AS enrolled, COALESCE(SUM(CASE WHEN effective_mode = 'strict' THEN 1 ELSE 0 END), 0) AS strict, "+
			"COALESCE(SUM(CASE WHEN effective_mode = 'speed_first' THEN 1 ELSE 0 END), 0) AS speed_first, "+
			"COALESCE(SUM(CASE WHEN phase = 'blocked' THEN 1 ELSE 0 END), 0) AS blocked, "+
			"COALESCE(SUM(CASE WHEN effective_mode <> ? OR applied_revision < ? OR phase <> 'active' THEN 1 ELSE 0 END), 0) AS waiting",
		target.TargetMode, target.Revision).Scan(&summary).Error; err != nil {
		return summary, err
	}
	var reasons []struct {
		Reason string
		Count  int64
	}
	if err := r.db.WithContext(ctx).Model(&BillingModeAccount{}).
		Where("effective_mode <> ? OR applied_revision < ? OR phase <> ?", target.TargetMode, target.Revision, "active").
		Select("CASE WHEN blocker = '' THEN 'waiting_for_controller' ELSE blocker END AS reason, COUNT(*) AS count").
		Group("blocker").Find(&reasons).Error; err != nil {
		return summary, err
	}
	if len(reasons) > 0 {
		summary.Reasons = make(map[string]int64, len(reasons))
		for _, value := range reasons {
			summary.Reasons[value.Reason] += value.Count
		}
	}
	if err := r.db.WithContext(ctx).Model(&BillingModeAccount{}).
		Where("effective_mode <> ? OR applied_revision < ? OR phase <> ?", target.TargetMode, target.Revision, "active").
		Select("user_id, effective_mode, ? AS target_mode, phase, CASE WHEN blocker = '' THEN 'waiting_for_controller' ELSE blocker END AS blocker, active_requests, pending_events, unknown_requests", target.TargetMode).
		Order("updated_at, user_id").Limit(20).Scan(&summary.Accounts).Error; err != nil {
		return summary, err
	}
	if err := r.db.WithContext(ctx).Model(&BillingModeRetiredGeneration{}).Where("closed_at = 0").Distinct("user_id").Count(&summary.RetainedAccounts).Error; err != nil {
		return summary, err
	}
	run, err := billingModeRedisIdentity(ctx, r.redis)
	if err != nil || run != r.runID {
		summary.Reason = "redis_continuity_unavailable"
		return summary, nil
	}
	summary.Ready = summary.Waiting == 0 && summary.Blocked == 0
	if summary.Blocked > 0 {
		summary.Reason = "account_reconciliation_required"
	} else if summary.Waiting > 0 {
		summary.Reason = "accounts_waiting_for_existing_work"
	}
	return summary, nil
}
