//go:build newapi_bonus_lookup_pilot && newapi_channel_counter_pilot

package channelcounterpilot

import (
	"context"
	"errors"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Source-only approved-when-run future fixture. The explicit opt-in, pinned
// PG18.6 isolated owner/endpoint, and clean-cluster preflight precede all DDL.
// Nested arms always roll back; old is the real ensureBonusSourceAccountTx.
func TestBonusLotLookupDifferentialPG186(t *testing.T) {
	// This external fixture is non-parallel and uses no Redis service. The
	// global flag defaults true even when there is no client. Never clear or
	// replace an initialized client; fail before calling the PG fixture.
	require.Nil(t, common.RDB, "fixture refuses an initialized Redis client")
	tx := openChannelCounterFixture(t)
	previousRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = previousRedisEnabled })
	for _, ddl := range []string{
		`ALTER TABLE pg_temp."CounterProbe_users" ADD quota bigint NOT NULL DEFAULT 0,
		 ADD quota_paid bigint NOT NULL DEFAULT 0, ADD quota_bonus bigint NOT NULL DEFAULT 0,
		 ADD quota_reward bigint NOT NULL DEFAULT 0`,
		`CREATE TEMP TABLE "CounterProbe_bonus_source_accounts" (user_id bigint PRIMARY KEY)`,
		`CREATE TEMP TABLE "CounterProbe_bonus_source_states" (lot_id bigint PRIMARY KEY, user_id bigint NOT NULL,
		 available bigint NOT NULL DEFAULT 0, outstanding bigint NOT NULL DEFAULT 0, expired bigint NOT NULL DEFAULT 0,
		 revoked bigint NOT NULL DEFAULT 0, legacy_restored bigint NOT NULL DEFAULT 0,
		 revocation_active boolean NOT NULL DEFAULT false)`,
		`CREATE TEMP TABLE "CounterProbe_bonus_source_lots" (id bigint PRIMARY KEY, user_id bigint NOT NULL,
		 grant_quota bigint NOT NULL, expires_at bigint NOT NULL DEFAULT 0, revocable boolean NOT NULL DEFAULT false)`,
	} {
		require.NoError(t, tx.Exec(ddl).Error)
	}
	stop := errors.New("rollback synthetic comparison arm")
	for _, tc := range []struct {
		name                                                                string
		n, badLot                                                           int
		past, absent, orphan, cross, overlap, cancel, negativeID, noAccount bool
		wantError                                                           bool
		previousReads, compactReads                                         int
	}{
		{name: "empty", n: 0, previousReads: 1, compactReads: 1},
		{name: "missing_account_refuses_bootstrap", noAccount: true},
		{name: "one_fallback", n: 1, previousReads: 2, compactReads: 2},
		{name: "two", n: 2, previousReads: 3, compactReads: 2},
		{name: "max", n: 128, previousReads: 129, compactReads: 2},
		{name: "over_limit_fallback", n: 129, previousReads: 130, compactReads: 130},
		{name: "paid_only_zero_bonus_historical_states", n: 4, past: true, previousReads: 5, compactReads: 2},
		{name: "missing", n: 2, badLot: 2, absent: true, wantError: true},
		{name: "cross_user", n: 2, badLot: 2, cross: true, wantError: true},
		{name: "orphan_final_count", n: 2, orphan: true, wantError: true, previousReads: 3, compactReads: 2},
		{name: "state_invalid", n: 2, badLot: 2, overlap: true, wantError: true},
		{name: "canceled_lot_lookup", n: 2, cancel: true, wantError: true},
		{name: "nonpositive_id_original_path", n: 2, negativeID: true, previousReads: 3, compactReads: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, compact := range []bool{false, true} {
				err := tx.Transaction(func(arm *gorm.DB) error {
					bonus := tc.n
					if tc.past {
						bonus = 0
					}
					require.NoError(t, arm.Exec(`INSERT INTO pg_temp."CounterProbe_users"(id,quota,quota_paid,quota_bonus) VALUES (1,?,10,?)`, 10+bonus, bonus).Error)
					if !tc.noAccount {
						require.NoError(t, arm.Exec(`INSERT INTO pg_temp."CounterProbe_bonus_source_accounts"(user_id) VALUES (1)`).Error)
					}
					for i := 1; i <= tc.n; i++ {
						id, owner, available, outstanding := i, 1, 1, 0
						if tc.negativeID && i == 1 {
							id = -i
						}
						if tc.past {
							available, outstanding = 0, 1
						}
						if tc.overlap && tc.badLot == i {
							outstanding++
						}
						if tc.cross && tc.badLot == i {
							owner = 2
						}
						require.NoError(t, arm.Exec(`INSERT INTO pg_temp."CounterProbe_bonus_source_states"(lot_id,user_id,available,outstanding) VALUES (?,1,?,?)`, id, available, outstanding).Error)
						if !tc.absent || tc.badLot != i {
							require.NoError(t, arm.Exec(`INSERT INTO pg_temp."CounterProbe_bonus_source_lots"(id,user_id,grant_quota) VALUES (?,?,1)`, id, owner).Error)
						}
					}
					if tc.orphan {
						require.NoError(t, arm.Exec(`INSERT INTO pg_temp."CounterProbe_bonus_source_lots"(id,user_id,grant_quota) VALUES (1001,1,1)`).Error)
					}
					ctx, cancel := context.WithCancel(arm.Statement.Context)
					defer cancel()
					reads := 0
					const callback = "source_pilot:count_or_cancel_bonus_lot_queries"
					require.NoError(t, arm.Callback().Query().Before("gorm:query").Register(callback, func(q *gorm.DB) {
						if q.Statement.Schema == nil || q.Statement.Schema.Table != "pg_temp.CounterProbe_bonus_source_lots" {
							return
						}
						reads++
						if tc.cancel {
							cancel()
						}
					}))
					defer func() { require.NoError(t, arm.Callback().Query().Remove(callback)) }()
					got := model.ProbeBonusSourceLotLookupTx(arm.WithContext(ctx), 1, compact)
					if tc.noAccount {
						require.ErrorIs(t, got, gorm.ErrRecordNotFound)
						require.Zero(t, reads, "bootstrap is never invoked by the tagged comparison")
						var accounts int64
						require.NoError(t, arm.Table(`pg_temp.CounterProbe_bonus_source_accounts`).Count(&accounts).Error)
						require.Zero(t, accounts)
					} else if tc.wantError {
						require.ErrorIs(t, got, model.ErrBonusSourceInvariant)
					} else {
						require.NoError(t, got)
					}
					wantReads := tc.previousReads
					if compact {
						wantReads = tc.compactReads
					}
					if wantReads > 0 {
						require.Equal(t, wantReads, reads)
					}
					if tc.cancel {
						require.Equal(t, 1, reads, "cancellation injected at lot lookup, not an earlier query")
					}
					return stop
				})
				require.ErrorIs(t, err, stop)
			}
		})
	}
}
