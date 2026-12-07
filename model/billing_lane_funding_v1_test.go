package model

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestBillingLaneV1FundingHasNoDefaultCapability(t *testing.T) {
	_, _, err := fundPaidLaneGrantV1Tx(nil, billingLaneV1LabCapability{}, billingLaneV1Binding{}, "", 0, 0)
	require.ErrorIs(t, err, errBillingLaneV1Sealed)
}

// Source-only regression, NOT EXECUTED. The model TestMain enforces loopback
// PG18.6/18.7. This adds an exact disposable DB-name prefix. Every fixture DDL,
// temporary seal removal, and synthetic financial row is rolled back, not
// committed. It does not stand in for later crash/COMMIT-ACK/concurrency tests.
func TestBillingLaneV1FundingPostgresAtomicEscrowAndSeals(t *testing.T) {
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" {
		t.Skip("requires dedicated PostgreSQL lane fixture")
	}
	require.Equal(t, "postgres", DB.Dialector.Name())
	require.False(t, common.RedisEnabled, "sealed lane fixture must not use shared Redis or cache")
	var name string
	require.NoError(t, DB.Raw("SELECT current_database()").Scan(&name).Error)
	require.True(t, strings.HasPrefix(name, "newapi_lane_fixture_"), "never run on an ordinary application database")
	tx := DB.Begin()
	require.NoError(t, tx.Error)
	t.Cleanup(func() { require.NoError(t, tx.Rollback().Error) })
	require.NoError(t, tx.Exec("SET LOCAL lane_v1.fixture_mode='isolated'").Error)
	require.NoError(t, tx.AutoMigrate(&BillingFinalization{}))
	for _, file := range []string{"01-sealed-schema.sql", "02-sealed-lifecycle.sql", "05-sealed-funding.sql"} {
		source, err := os.ReadFile(filepath.Join("..", "ops", "upgrade", "lane-v1", file))
		require.NoError(t, err)
		// Keep PL/pgSQL BEGIN blocks. Strip only the outer exact transaction lines,
		// so schema+fixture remain inside this rollback-only connection.
		lines := strings.Split(string(source), "\n")
		var kept []string
		for _, line := range lines {
			if line != "BEGIN;" && line != "COMMIT;" {
				kept = append(kept, line)
			}
		}
		require.NoError(t, tx.Exec(strings.Join(kept, "\n")).Error)
	}
	user := User{Username: "lane-funding-fixture", AffCode: "lane-funding-fixture", Status: common.UserStatusEnabled,
		Role: common.RoleCommonUser, Quota: 100, QuotaPaid: 100, AuthVersion: 1, CacheRevision: 1}
	require.NoError(t, tx.Create(&user).Error)
	token := Token{UserId: user.Id, Key: "fixture-key-not-a-usable-credential", Name: "lane-fixture", Status: common.TokenStatusEnabled,
		ExpiredTime: -1, RemainQuota: 120, UsedQuota: 7, CacheRevision: 1}
	require.NoError(t, tx.Create(&token).Error)
	b := billingLaneV1Binding{LaneID: "fixture-lane", Epoch: 1, Generation: 1, UserID: user.Id, TokenID: token.Id,
		TokenFingerprint: BillingTokenFingerprint(token.Key), TokenRevision: 1, UserAuthVersion: 1, UserRevision: 1}
	var now int64
	require.NoError(t, tx.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error)
	cap := billingLaneV1LabCapability{isolatedFixture: true}
	assertCounters := func(paid, remain, used int) {
		t.Helper()
		var u User
		var key Token
		require.NoError(t, tx.First(&u, user.Id).Error)
		require.NoError(t, tx.First(&key, token.Id).Error)
		assert.Equal(t, paid, u.QuotaPaid)
		assert.Equal(t, paid, u.Quota)
		assert.Equal(t, remain, key.RemainQuota)
		assert.Equal(t, used, key.UsedQuota)
	}
	// GORM cannot clear an inherited true flag using Session(false). Reject
	// this handle before mutation rather than silently skipping the savepoint.
	disabled := tx.Session(&gorm.Session{DisableNestedTransaction: true})
	disabled = disabled.Session(&gorm.Session{DisableNestedTransaction: false})
	require.True(t, disabled.DisableNestedTransaction)
	_, _, err := fundPaidLaneGrantV1Tx(disabled, cap, b, "fund-disabled", 30, now+3600)
	require.ErrorIs(t, err, errBillingLaneV1Sealed)
	assertCounters(100, 120, 7)
	_, _, err = fundPaidLaneGrantV1Tx(tx, cap, b, "fund-a", 30, now+3600)
	require.Error(t, err, "default schema seals must reject funding")
	assertCounters(100, 120, 7)
	// Explicit fixture-only unsealing on this rollback-only database connection.
	for _, table := range []string{"controls", "grants", "transfers"} {
		require.NoError(t, tx.Exec("ALTER TABLE public.billing_lane_"+table+"_v1 DROP CONSTRAINT billing_lane_"+table+"_v1_sealed").Error)
	}
	receipt, replayed, err := fundPaidLaneGrantV1Tx(tx, cap, b, "fund-a", 30, now+3600)
	require.NoError(t, err)
	assert.False(t, replayed)
	assert.Equal(t, 7, receipt.KeyUsed)
	assertCounters(70, 90, 7)
	require.NoError(t, tx.Exec("SET CONSTRAINTS billing_lane_grant_transfer_v1_fk IMMEDIATE").Error)
	again, replayed, err := fundPaidLaneGrantV1Tx(tx, cap, b, "fund-a", 30, now+3600)
	require.NoError(t, err)
	assert.True(t, replayed)
	assert.Equal(t, receipt, again)
	assertCounters(70, 90, 7)
	for _, tc := range []struct {
		name, table, column string
	}{
		{"header_total", "balance_ledger_operations", "total_before"},
		{"line_total", "balance_ledger", "total_after"},
		{"line_operator", "balance_ledger", "operator_id"},
	} {
		t.Run("replay_rejects_"+tc.name, func(t *testing.T) {
			require.NoError(t, tx.SavePoint("funding_replay_corruption").Error)
			t.Cleanup(func() {
				require.NoError(t, tx.RollbackTo("funding_replay_corruption").Error)
				require.NoError(t, tx.Exec("RELEASE SAVEPOINT funding_replay_corruption").Error)
			})
			changed := tx.Table(tc.table).Where("idempotency_key=?", "lane:allocation:v1:fund-a").
				Update(tc.column, gorm.Expr(tc.column+" + 1"))
			require.NoError(t, changed.Error)
			require.EqualValues(t, 1, changed.RowsAffected)
			got, replayed, err := fundPaidLaneGrantV1Tx(tx, cap, b, "fund-a", 30, now+3600)
			require.ErrorIs(t, err, errBillingLaneV1Owner)
			require.False(t, replayed)
			require.Equal(t, billingLaneV1Transfer{}, got)
			assertCounters(70, 90, 7)
		})
	}
	_, _, err = fundPaidLaneGrantV1Tx(tx, cap, b, "fund-a", 31, now+3600)
	require.Error(t, err)
	assertCounters(70, 90, 7)
	future := b
	future.Epoch++
	future.Generation++
	_, _, err = fundPaidLaneGrantV1Tx(tx, cap, future, "fund-b", 20, now+3600)
	require.Error(t, err, "an active grant cannot be reassigned even if its lease later expires")
	assertCounters(70, 90, 7)
	require.NoError(t, tx.Exec("SET CONSTRAINTS billing_lane_grant_transfer_v1_fk DEFERRED").Error)
	require.NoError(t, tx.Exec(`CREATE FUNCTION pg_temp.reject_lane_fixture_transfer() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture transfer write failure'; END $$; CREATE TRIGGER fixture_transfer_failure BEFORE INSERT ON public.billing_lane_transfers_v1 FOR EACH ROW WHEN (NEW.transfer_id='fund-failure') EXECUTE FUNCTION pg_temp.reject_lane_fixture_transfer()`).Error)
	other := b
	other.LaneID = "fixture-other"
	_, _, err = fundPaidLaneGrantV1Tx(tx, cap, other, "fund-failure", 20, now+3600)
	require.Error(t, err)
	assertCounters(70, 90, 7) // savepoint must roll back wallet AND original Key
	var count int64
	require.NoError(t, tx.Table("public.billing_lane_grants_v1").Where("lane_id=?", other.LaneID).Count(&count).Error)
	assert.Zero(t, count)
	require.NoError(t, tx.Model(&BalanceLedgerOperation{}).Where("idempotency_key=?", "lane:allocation:v1:fund-failure").Count(&count).Error)
	assert.Zero(t, count)
	// A SQL error rolls back the nested primitive, not this inspection transaction.
	require.NoError(t, tx.Exec("SELECT 1").Error)
}

// Keep the fixture's explicit caller-owned transaction contract visible to the
// compiler without introducing any runtime constructor for its capability.
var _ func(*gorm.DB, billingLaneV1LabCapability, billingLaneV1Binding, string, int, int64) (billingLaneV1Transfer, bool, error) = fundPaidLaneGrantV1Tx
