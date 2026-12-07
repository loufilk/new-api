package model

import (
	"context"
	"crypto/sha256"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Compare against the existing full-row readers, including actual nullable PG
// columns. These are the values consumed by the unchanged key authorizer.
func laneKeyAuthorityFields(user User, token Token) []any {
	return []any{user.Id, user.Status, user.AuthVersion, user.CacheRevision, user.DeletedAt,
		token.Id, token.UserId, token.Key, token.Status, token.CacheRevision, token.DeletedAt,
		token.ExpiredTime, token.RemainQuota, token.UnlimitedQuota, token.ModelLimitsEnabled,
		token.ModelLimits, token.AllowIps, token.Group, token.CrossGroupRetry, token.AutoGroups, token.SmartRouting}
}

func TestFundedLaneRuntimeKeySnapshotPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	r, observer := newFundedOwnerObservedRuntime(t, f)
	binding := f.grant("snapshot-fields").binding()

	compare := func(t *testing.T, requireFinite bool) (User, Token, int64) {
		t.Helper()
		var user User
		var token Token
		var now int64
		require.NoError(t, r.transaction(t.Context(), func(tx *gorm.DB) error {
			var before, after int64
			require.NoError(t, tx.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&before).Error)
			first, _, _ := observer.snapshot()
			var err error
			user, token, now, err = readBillingLaneV1KeySnapshotTx(tx, r.store.cap, binding, requireFinite)
			require.NoError(t, err)
			last, _, _ := observer.snapshot()
			require.Equal(t, 1, last-first, "one real client SQL call for all live identity and clock fields")
			var fullUser User
			var fullToken Token
			require.NoError(t, tx.Session(&gorm.Session{NewDB: true}).First(&fullUser, binding.UserID).Error)
			tokens := tx.Session(&gorm.Session{NewDB: true})
			if requireFinite {
				tokens = tokens.Where("unlimited_quota IS FALSE")
			}
			require.NoError(t, tokens.First(&fullToken, binding.TokenID).Error)
			require.Equal(t, laneKeyAuthorityFields(fullUser, fullToken), laneKeyAuthorityFields(user, token))
			require.NoError(t, tx.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&after).Error)
			require.GreaterOrEqual(t, now, before)
			require.LessOrEqual(t, now, after)
			return nil
		}))
		return user, token, now
	}

	t.Run("one_live_query_matches_full_rows", func(t *testing.T) {
		compare(t, false)
		compare(t, true)
	})

	t.Run("updated_permission_fields_are_loaded_again", func(t *testing.T) {
		ips := "127.0.0.0/8,192.0.2.5"
		require.NoError(t, f.admin.Model(&User{}).Where("id=?", f.user.Id).Updates(map[string]any{
			"status": common.UserStatusDisabled, "auth_version": 7, "cache_revision": 8}).Error)
		require.NoError(t, f.admin.Model(&Token{}).Where("id=?", f.token.Id).Updates(map[string]any{
			"key": "updated-live-authority-key", "status": common.TokenStatusDisabled, "cache_revision": 9,
			"expired_time": 1, "unlimited_quota": false,
			"model_limits_enabled": true, "model_limits": "native-test,second-model", "allow_ips": ips,
			"group": "snapshot-group", "cross_group_retry": true, "auto_groups": `["snapshot-group"]`, "smart_routing": true}).Error)
		user, token, now := compare(t, false)
		require.Equal(t, int64(7), user.AuthVersion)
		require.Equal(t, int64(8), user.CacheRevision)
		require.Equal(t, int64(9), token.CacheRevision)
		require.Equal(t, &ips, token.AllowIps)
		require.True(t, token.ModelLimitsEnabled && token.CrossGroupRetry && token.SmartRouting)
		require.Less(t, token.ExpiredTime, now)
	})

	t.Run("nullable_values_and_strict_send_finite_condition", func(t *testing.T) {
		require.NoError(t, f.admin.Exec(`UPDATE public.tokens SET unlimited_quota=NULL,
 model_limits_enabled=NULL,model_limits=NULL,allow_ips=NULL,"group"=NULL,
 cross_group_retry=NULL,auto_groups=NULL,smart_routing=NULL WHERE id=?`, f.token.Id).Error)
		_, token, _ := compare(t, false)
		require.False(t, token.UnlimitedQuota)
		require.Nil(t, token.AllowIps)
		require.Empty(t, token.Group)
		require.ErrorIs(t, r.transaction(t.Context(), func(tx *gorm.DB) error {
			_, _, _, err := readBillingLaneV1KeySnapshotTx(tx, r.store.cap, binding, true)
			return err
		}), gorm.ErrRecordNotFound)
	})

	t.Run("missing_or_soft_deleted_identities_are_rejected", func(t *testing.T) {
		for _, target := range []string{"missing_user", "missing_token", "deleted_user", "deleted_token"} {
			t.Run(target, func(t *testing.T) {
				ref := binding
				switch target {
				case "missing_user":
					ref.UserID += 100
				case "missing_token":
					ref.TokenID += 100
				case "deleted_user":
					require.NoError(t, f.admin.Exec("UPDATE public.users SET deleted_at=clock_timestamp() WHERE id=?", f.user.Id).Error)
					t.Cleanup(func() {
						require.NoError(t, f.admin.Exec("UPDATE public.users SET deleted_at=NULL WHERE id=?", f.user.Id).Error)
					})
				case "deleted_token":
					require.NoError(t, f.admin.Exec("UPDATE public.tokens SET deleted_at=clock_timestamp() WHERE id=?", f.token.Id).Error)
					t.Cleanup(func() {
						require.NoError(t, f.admin.Exec("UPDATE public.tokens SET deleted_at=NULL WHERE id=?", f.token.Id).Error)
					})
				}
				require.ErrorIs(t, r.transaction(t.Context(), func(tx *gorm.DB) error {
					_, _, _, err := readBillingLaneV1KeySnapshotTx(tx, r.store.cap, ref, false)
					return err
				}), gorm.ErrRecordNotFound)
			})
		}
	})

	t.Run("runtime_snapshot_adds_no_root_row_lock", func(t *testing.T) {
		require.NoError(t, r.transaction(t.Context(), func(tx *gorm.DB) error {
			_, _, _, err := readBillingLaneV1KeySnapshotTx(tx, r.store.cap, binding, false)
			require.NoError(t, err)
			return f.admin.Transaction(func(other *gorm.DB) error {
				var id int
				if err := other.Raw("SELECT id FROM public.users WHERE id=? FOR UPDATE NOWAIT", f.user.Id).Scan(&id).Error; err != nil {
					return err
				}
				return other.Raw("SELECT id FROM public.tokens WHERE id=? FOR UPDATE NOWAIT", f.token.Id).Scan(&id).Error
			})
		}))
	})

	t.Run("another_pool_or_nontransaction_cannot_supply_snapshot", func(t *testing.T) {
		require.ErrorIs(t, f.admin.Transaction(func(tx *gorm.DB) error {
			_, _, _, err := readBillingLaneV1KeySnapshotTx(tx, r.store.cap, binding, false)
			return err
		}), ErrFundedLaneV1Unavailable)
		_, _, _, err := readBillingLaneV1KeySnapshotTx(r.main.WithContext(context.Background()), r.store.cap, binding, false)
		require.ErrorIs(t, err, ErrFundedLaneV1Unavailable)
	})
}

func TestFundedLaneRuntimeKeySnapshotRevocationPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	grant := f.grant("snapshot-revocation")
	_, err := f.r.FundGrant(t.Context(), grant, "snapshot-revocation-fund", 100, time.Now().Unix()+600,
		FundedLaneV1GrantLimits{MaxPending: 2, MaxReservedQuota: 100})
	require.NoError(t, err)
	ref, quote, body := f.owner(t, grant, "snapshot-revocation-owner")
	_, err = f.r.Reserve(t.Context(), ref, quote, "127.0.0.1")
	require.NoError(t, err)
	// The installed scope trigger stops the original grant before this security
	// change commits. A later stage must not reuse Reserve's identity snapshot.
	require.NoError(t, f.admin.Model(&Token{}).Where("id=?", f.token.Id).Updates(map[string]any{
		"status": common.TokenStatusDisabled, "cache_revision": 2}).Error)
	_, attempt, err := f.r.PrepareFencedDispatch(t.Context(), ref, sha256.Sum256(body), "127.0.0.1")
	require.Error(t, err)
	require.Nil(t, attempt)
	stored, err := f.r.Lookup(t.Context(), ref)
	require.NoError(t, err)
	require.Equal(t, "lane_held_v1", stored.State)
	snapshot, err := f.r.SnapshotGrant(t.Context(), grant)
	require.NoError(t, err)
	require.Equal(t, ref.Reserved, snapshot.Held)
	require.Equal(t, 0, snapshot.Spent)
}
