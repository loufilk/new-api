//go:build billing_lane_original_key_fence_qa && !scoped_chat_original_pg_qa

package model

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/scopedoriginalpgqa"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

var laneKeyFenceQATestWriter *laneKeyFenceQAWriter

// Install only the lane test slot; the existing scoped Chat slot is untouched.
func init() { laneKeyFenceQATestMain = runLaneKeyFenceQAMain }

func runLaneKeyFenceQAMain(m *testing.M) int {
	refuse := func() int {
		_, _ = fmt.Fprintln(os.Stderr, "original Key fence QA selector refused before database connection")
		return 2
	}
	if !flag.Parsed() {
		flag.Parse()
	}
	countExplicit := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "test.count" {
			countExplicit = true
		}
	})
	laneOptIn, laneOptInSet := os.LookupEnv(laneKeyFenceQAOptInEnvironment)
	if !countExplicit || laneKeyFenceQASelection(true, laneOptInSet, laneOptIn, os.Getenv(scopedoriginalpgqa.OptInEnvironment)) != scopedoriginalpgqa.Dedicated {
		return refuse()
	}
	for name, want := range map[string]string{"test.run": "^TestBillingLaneOriginalKeyFenceQA$", "test.count": "1",
		"test.skip": "", "test.list": "", "test.cpu": "", "test.bench": "", "test.fuzz": "", "test.fuzzworker": "false", "test.parallel": "1"} {
		f := flag.Lookup(name)
		if f == nil || f.Value.String() != want {
			return refuse()
		}
	}
	for _, name := range []string{"TEST_MODEL_POSTGRES_DSN", "TEST_MODEL_MYSQL_DSN", "SQL_DSN", "LOG_SQL_DSN",
		"REDIS_CONN_STRING", "TEST_SCOPED_CHAT_RUNTIME_DSN", laneOuterCommitOptIn} {
		if os.Getenv(name) != "" {
			return refuse()
		}
	}
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "PG") {
			return refuse()
		}
	}
	if common.RedisEnabled || billingLaneV1CredentialIntegration {
		return refuse()
	}
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	initCol()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	w, err := openLaneKeyFenceQAWriter(ctx)
	if err != nil {
		return refuse()
	}
	defer func() { _ = w.pool.Close() }()
	// Native connection + catalog validation, no migration/setup or synthetic
	// money insertion. A failed preflight cannot enter m.Run or a fallback DB.
	tx, err := w.begin(ctx)
	if err != nil {
		return refuse()
	}
	if err := tx.Rollback().Error; err != nil {
		return refuse()
	}
	laneKeyFenceQATestWriter = w
	return m.Run()
}

// UNRUN: pure transition assertions plus a native original-writer rollback
// case. The sequential planner cases are NOT a claim of concurrent dispatch
// or end-to-end transport acceptance; that coverage gap is explicit in README.
func TestBillingLaneOriginalKeyFenceQA(t *testing.T) {
	require.NotNil(t, laneKeyFenceQATestWriter)
	t.Run("exact_single_generation_only", func(t *testing.T) {
		g, _ := laneV1PlanFixture()
		g.Binding = laneKeyFenceQABinding()
		require.NoError(t, requireLaneKeyFenceQAExactGrant([]billingLaneV1Grant{g}))
		require.Error(t, requireLaneKeyFenceQAExactGrant(nil))
		require.Error(t, requireLaneKeyFenceQAExactGrant([]billingLaneV1Grant{g, g}))
		changed := g
		changed.Binding.Generation++
		require.Error(t, requireLaneKeyFenceQAExactGrant([]billingLaneV1Grant{changed}))
		changed = g
		changed.Binding.TokenRevision++
		require.Error(t, requireLaneKeyFenceQAExactGrant([]billingLaneV1Grant{changed}))
		changed = g
		changed.Phase = "stopped"
		require.Error(t, requireLaneKeyFenceQAExactGrant([]billingLaneV1Grant{changed}))
	})
	t.Run("stop_before_dispatch_denies", func(t *testing.T) {
		grant, owner := laneV1PlanFixture()
		grant, err := planBillingLaneV1Reserve(grant, owner, 100)
		require.NoError(t, err)
		before := grant
		grant, err = planBillingLaneV1Stop(grant)
		require.NoError(t, err)
		before.Phase = "stopped"
		require.Equal(t, before, grant, "stop changes phase only")
		plan, err := planBillingLaneV1Event(grant, owner, laneV1PlanEvent(owner, laneV1Dispatch, 0))
		require.Error(t, err)
		require.False(t, plan.DispatchRecorded)
		require.Equal(t, owner, plan.Owner)
	})
	t.Run("dispatch_before_stop_preserves_unknown", func(t *testing.T) {
		grant, owner := laneV1PlanFixture()
		grant, err := planBillingLaneV1Reserve(grant, owner, 100)
		require.NoError(t, err)
		plan, err := planBillingLaneV1Event(grant, owner, laneV1PlanEvent(owner, laneV1Dispatch, 0))
		require.NoError(t, err)
		require.True(t, plan.DispatchRecorded)
		plan, err = planBillingLaneV1Event(plan.Grant, plan.Owner, laneV1PlanEvent(owner, laneV1Unknown, 0))
		require.NoError(t, err)
		beforeOwner, beforeGrant := plan.Owner, plan.Grant
		stopped, err := planBillingLaneV1Stop(plan.Grant)
		require.NoError(t, err)
		beforeGrant.Phase = "stopped"
		require.Equal(t, beforeGrant, stopped)
		require.Equal(t, beforeOwner, plan.Owner)
		_, err = planBillingLaneV1Event(stopped, plan.Owner, laneV1PlanEvent(owner, laneV1Refund, 0))
		require.Error(t, err, "stopping never makes unknown funds refundable")
		_, err = planBillingLaneV1Drain(stopped)
		require.Error(t, err, "lease/stop cannot reclaim outstanding money")
	})
	t.Run("original_write_and_stop_rollback_together", func(t *testing.T) {
		w := laneKeyFenceQATestWriter
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		before := laneKeyFenceQASnapshot(t, w.db.WithContext(ctx))
		require.Equal(t, common.TokenStatusEnabled, before.token.Status)
		require.Equal(t, int64(1), before.token.CacheRevision)
		require.Equal(t, "open", before.grant.Phase)
		require.True(t, before.grant.valid())
		require.Positive(t, before.grant.Held)
		require.NotEmpty(t, before.owners)
		for _, owner := range before.owners {
			require.True(t, owner.matches(laneKeyFenceQABinding()))
		}
		tx, err := w.begin(ctx)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback().Error }()
		require.NoError(t, w.prepareDisableTx(tx))
		prepared := laneKeyFenceQASnapshot(t, tx)
		require.Equal(t, common.TokenStatusDisabled, prepared.token.Status)
		require.Equal(t, int64(2), prepared.token.CacheRevision)
		require.Equal(t, "stopped", prepared.grant.Phase)
		// Fixed native server error after both writes, not a fake GORM result,
		// injectable adapter, or arbitrary production fault callback.
		require.Error(t, tx.Exec("SELECT 1/0").Error)
		require.Error(t, tx.Commit().Error)
		require.Equal(t, before, laneKeyFenceQASnapshot(t, w.db.WithContext(ctx)))
	})
	t.Run("committed_stop_preserves_all_money_and_owner", func(t *testing.T) {
		w := laneKeyFenceQATestWriter
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		before := laneKeyFenceQASnapshot(t, w.db.WithContext(ctx))
		require.NoError(t, w.disable(ctx))
		after := laneKeyFenceQASnapshot(t, w.db.WithContext(ctx))
		before.token.Status = common.TokenStatusDisabled
		before.token.CacheRevision++
		before.grant.Phase = "stopped"
		require.Equal(t, before, after, "no wallet, Key quota, owner, quote, held/unknown or evidence mutation")
		require.Error(t, w.disable(ctx), "acknowledgement ambiguity must not silently rotate the fixed generation")
		require.Equal(t, after, laneKeyFenceQASnapshot(t, w.db.WithContext(ctx)))
	})
}

type laneKeyFenceQARows struct {
	user   User
	token  Token
	grant  billingLaneV1Grant
	owners []billingLaneV1Owner
}

func laneKeyFenceQASnapshot(t *testing.T, db *gorm.DB) laneKeyFenceQARows {
	t.Helper()
	var rows laneKeyFenceQARows
	require.NoError(t, db.Session(&gorm.Session{NewDB: true}).Select("id", "status", "role", "auth_version", "cache_revision", "quota", "quota_paid", "quota_bonus", "quota_reward", "used_quota", "request_count").First(&rows.user, laneKeyFenceQAUserID).Error)
	require.NoError(t, db.Session(&gorm.Session{NewDB: true}).Select("id", "user_id", "status", "cache_revision", "remain_quota", "used_quota", "unlimited_quota").First(&rows.token, laneKeyFenceQATokenID).Error)
	require.NoError(t, db.Session(&gorm.Session{NewDB: true}).Table("public.billing_lane_grants_v1").Where("lane_id = ? AND funding_epoch = ?", "original-key-fence-qa", 1).Take(&rows.grant).Error)
	require.NoError(t, db.Session(&gorm.Session{NewDB: true}).Table("public.billing_finalizations").Order("request_id").Find(&rows.owners).Error)
	return rows
}
