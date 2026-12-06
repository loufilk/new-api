//go:build newapi_bonus_lookup_pilot

package model

import (
	"errors"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ProbeBonusSourceLotLookupTx is a test-tag-only differential entry. It calls
// the exact current source for the baseline; active writers never call this.
// Only the temporary relations on the existing PG18.6 channel fixture are
// admissible. Preflight in the external fixture separately pins the backend,
// provisioned cluster, loopback port, isolated owner and transaction.
func ProbeBonusSourceLotLookupTx(tx *gorm.DB, userID int, compact bool) error {
	if userID <= 0 || tx == nil || tx.Config == nil || tx.Statement == nil || tx.NamingStrategy == nil ||
		tx.Dialector == nil || tx.Dialector.Name() != "postgres" || tx.DryRun || tx.Error != nil || tx.Statement.ConnPool == nil || common.RedisEnabled || common.RDB != nil {
		return ErrBonusSourceInvariant
	}
	if _, ok := tx.Statement.ConnPool.(gorm.TxCommitter); !ok {
		return ErrBonusSourceInvariant
	}
	for _, model := range []struct{ name, table string }{
		{"User", "pg_temp.CounterProbe_users"},
		{"BonusSourceAccount", "pg_temp.CounterProbe_bonus_source_accounts"},
		{"BonusSourceState", "pg_temp.CounterProbe_bonus_source_states"},
		{"BonusSourceLot", "pg_temp.CounterProbe_bonus_source_lots"},
	} {
		if tx.NamingStrategy.TableName(model.name) != model.table {
			return ErrBonusSourceInvariant
		}
	}
	// BalanceLedger implements TableName independently of the naming strategy.
	// Account-create fallback could therefore read the persistent ledger. This
	// tagged probe only permits existing accounts, so it never reaches it.
	ctx := tx.Statement.Context
	var safe bool
	if err := tx.Statement.ConnPool.QueryRowContext(ctx, `SELECT
 current_setting('application_name')='newapi_channel_counter_fixture'
 AND current_setting('server_version_num')='180006'
 AND left(current_database(),18)='newapi_cc_fixture_'
 AND pg_my_temp_schema()<>0
 AND (SELECT count(*) FROM pg_catalog.pg_class c WHERE c.relnamespace=pg_my_temp_schema() AND c.relkind='r'
  AND c.relname IN ('CounterProbe_users','CounterProbe_bonus_source_accounts','CounterProbe_bonus_source_states','CounterProbe_bonus_source_lots'))=4`).Scan(&safe); err != nil || !safe {
		return ErrBonusSourceInvariant
	}
	fresh := func() *gorm.DB { return tx.Session(&gorm.Session{NewDB: true}) }
	var user User
	if err := fresh().Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "quota", "quota_paid", "quota_bonus", "quota_reward").First(&user, userID).Error; err != nil {
		return err
	}
	var account BonusSourceAccount
	if err := fresh().First(&account, user.Id).Error; err != nil {
		return err // tagged fixture only; refuse rather than creating an account
	}
	if !compact {
		return ensureBonusSourceAccountTx(fresh(), &user)
	}
	return ensureExistingBonusSourceAccountCompactPilotTx(fresh(), &user)
}

// Mirrors only the existing-account path, not account creation/backfill. The
// caller owns the exact User row lock and plain immutable lot relation. Zero
// available quota is not an excuse to skip historical one-or-many states.
func ensureExistingBonusSourceAccountCompactPilotTx(tx *gorm.DB, user *User) error {
	if err := validateBonusWallet(user); err != nil {
		return err
	}
	var account BonusSourceAccount
	if err := tx.First(&account, user.Id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrBonusSourceInvariant
		}
		return err
	}
	var states []BonusSourceState
	if err := tx.Where("user_id = ?", user.Id).Find(&states).Error; err != nil {
		return err
	}
	byID, err := preloadBonusSourceLotsPilotTx(tx, states)
	if err != nil {
		return err
	}
	total := 0
	for _, s := range states {
		var lot BonusSourceLot
		if byID == nil {
			if err := tx.First(&lot, s.LotID).Error; err != nil {
				return ErrBonusSourceInvariant
			}
		} else {
			var found bool
			lot, found = byID[s.LotID]
			if !found {
				return ErrBonusSourceInvariant
			}
		}
		if lot.UserID != user.Id || s.Available < 0 || s.Outstanding < 0 || s.Expired < 0 || s.Revoked < 0 || s.LegacyRestored < 0 || lot.GrantQuota < 0 || lot.GrantQuota > common.MaxWalletQuota || lot.ExpiresAt < 0 || s.RevocationActive && !lot.Revocable || s.Available > lot.GrantQuota || s.Outstanding > lot.GrantQuota-s.Available || s.Expired > lot.GrantQuota-s.Available-s.Outstanding || s.Revoked > lot.GrantQuota-s.Available-s.Outstanding-s.Expired || s.LegacyRestored != lot.GrantQuota-s.Available-s.Outstanding-s.Expired-s.Revoked || s.Available > common.MaxWalletQuota-total {
			return ErrBonusSourceInvariant
		}
		total += s.Available
	}
	if total != user.QuotaBonus {
		return ErrBonusSourceInvariant
	}
	var lots int64
	if err := tx.Model(&BonusSourceLot{}).Where("user_id = ?", user.Id).Count(&lots).Error; err != nil {
		return err
	}
	if lots != int64(len(states)) {
		return ErrBonusSourceInvariant
	}
	return nil
}

func preloadBonusSourceLotsPilotTx(tx *gorm.DB, states []BonusSourceState) (map[int64]BonusSourceLot, error) {
	if len(states) < 2 || len(states) > 128 {
		return nil, nil
	}
	ids := make([]int64, 0, len(states))
	seen := make(map[int64]struct{}, len(states))
	for _, s := range states {
		if _, duplicate := seen[s.LotID]; s.LotID <= 0 || duplicate {
			return nil, nil
		}
		seen[s.LotID] = struct{}{}
		ids = append(ids, s.LotID)
	}
	var lots []BonusSourceLot
	// Read by original IDs WITHOUT filtering user: the following ordered
	// invariant check distinguishes bad ownership the same way as First.
	if err := tx.Where("id IN ?", ids).Find(&lots).Error; err != nil {
		return nil, ErrBonusSourceInvariant
	}
	byID := make(map[int64]BonusSourceLot, len(lots))
	for _, lot := range lots {
		if _, requested := seen[lot.ID]; !requested {
			return nil, ErrBonusSourceInvariant
		}
		if _, duplicate := byID[lot.ID]; duplicate {
			return nil, ErrBonusSourceInvariant
		}
		byID[lot.ID] = lot
	}
	return byID, nil
}
