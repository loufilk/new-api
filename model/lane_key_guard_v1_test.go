package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func laneV1KeyFixture() (User, Token, billingLaneV1Grant, billingLaneV1Owner, billingLaneV1KeyRequest) {
	grant, owner := laneV1PlanFixture()
	key := "synthetic-lane-key-only"
	grant.Binding.TokenFingerprint = BillingTokenFingerprint(key)
	owner.TokenFingerprint = grant.Binding.TokenFingerprint
	owner.Quote = []byte(`{"version":1,"group":"paid-test","model":"synthetic-model","group_config_version":7}`)
	user := User{Id: grant.Binding.UserID, Status: common.UserStatusEnabled, AuthVersion: grant.Binding.UserAuthVersion, CacheRevision: grant.Binding.UserRevision}
	token := Token{Id: grant.Binding.TokenID, UserId: user.Id, Key: key, Status: common.TokenStatusEnabled,
		CacheRevision: grant.Binding.TokenRevision, ExpiredTime: -1, RemainQuota: 0, Group: "paid-test",
		ModelLimitsEnabled: true, ModelLimits: "synthetic-model"}
	request := billingLaneV1KeyRequest{Source: billingLaneV1Source, Model: "synthetic-model", Group: "paid-test",
		KeyFingerprint: grant.Binding.TokenFingerprint, ClientIP: "127.0.0.1"}
	return user, token, grant, owner, request
}

func TestBillingLaneV1KeyBudgetNeverAugmentsOrdinaryQuota(t *testing.T) {
	user, token, grant, owner, request := laneV1KeyFixture()
	budget, err := billingLaneV1CurrentKeyBudget(user, token, grant, owner, billingLaneV1GroupAuthority{version: 7}, request, 100)
	require.NoError(t, err)
	require.Equal(t, 100, budget)
	require.Zero(t, token.RemainQuota)
	require.Equal(t, common.TokenStatusExhausted, token.EffectiveStatus(100), "ordinary and directory behavior is not re-enabled by escrow")
	require.False(t, billingLaneV1CredentialIntegration)
	// Default-off wrappers must not access even a nil database.
	require.NoError(t, requireBillingLaneV1UserDrainedTx(nil, user.Id))
	require.NoError(t, requireBillingLaneV1TokenDrainedTx(nil, user.Id, token.Id))
	require.NoError(t, requireBillingLaneV1NamespaceDrainedTx(nil))
	require.NoError(t, stopBillingLaneV1UserGrantsTx(nil, user.Id))
	require.NoError(t, stopBillingLaneV1TokenGrantsTx(nil, user.Id, token.Id))
	require.NoError(t, requireBillingLaneV1TokenDeletionDrainedTx(nil, user.Id, token.Id))
	require.NoError(t, requireBillingLaneV1UserDeletionDrainedTx(nil, user.Id))
}

func TestBillingLaneV1KeyBudgetFencesCurrentAuthority(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*User, *Token, *billingLaneV1Grant, *billingLaneV1KeyRequest)
	}{
		{"disabled-user", func(u *User, _ *Token, _ *billingLaneV1Grant, _ *billingLaneV1KeyRequest) {
			u.Status = common.UserStatusDisabled
		}},
		{"deleted-user", func(u *User, _ *Token, _ *billingLaneV1Grant, _ *billingLaneV1KeyRequest) { u.DeletedAt.Valid = true }},
		{"auth-version", func(u *User, _ *Token, _ *billingLaneV1Grant, _ *billingLaneV1KeyRequest) { u.AuthVersion++ }},
		{"user-revision", func(u *User, _ *Token, _ *billingLaneV1Grant, _ *billingLaneV1KeyRequest) { u.CacheRevision++ }},
		{"disabled-key", func(_ *User, k *Token, _ *billingLaneV1Grant, _ *billingLaneV1KeyRequest) {
			k.Status = common.TokenStatusDisabled
		}},
		{"expired-key", func(_ *User, k *Token, _ *billingLaneV1Grant, _ *billingLaneV1KeyRequest) { k.ExpiredTime = 100 }},
		{"deleted-key", func(_ *User, k *Token, _ *billingLaneV1Grant, _ *billingLaneV1KeyRequest) { k.DeletedAt.Valid = true }},
		{"key-revision", func(_ *User, k *Token, _ *billingLaneV1Grant, _ *billingLaneV1KeyRequest) { k.CacheRevision++ }},
		{"key-rotation", func(_ *User, k *Token, _ *billingLaneV1Grant, _ *billingLaneV1KeyRequest) { k.Key = "replacement-key" }},
		{"key-ownership", func(_ *User, k *Token, _ *billingLaneV1Grant, _ *billingLaneV1KeyRequest) { k.UserId++ }},
		{"unlimited", func(_ *User, k *Token, _ *billingLaneV1Grant, _ *billingLaneV1KeyRequest) { k.UnlimitedQuota = true }},
		{"negative-root", func(_ *User, k *Token, _ *billingLaneV1Grant, _ *billingLaneV1KeyRequest) { k.RemainQuota = -1 }},
		{"smart-routing", func(_ *User, k *Token, _ *billingLaneV1Grant, _ *billingLaneV1KeyRequest) { k.SmartRouting = true }},
		{"auto-group", func(_ *User, k *Token, _ *billingLaneV1Grant, _ *billingLaneV1KeyRequest) { k.Group = "auto" }},
		{"retry-group", func(_ *User, k *Token, _ *billingLaneV1Grant, _ *billingLaneV1KeyRequest) { k.CrossGroupRetry = true }},
		{"foreign-source", func(_ *User, _ *Token, _ *billingLaneV1Grant, r *billingLaneV1KeyRequest) { r.Source = "wallet" }},
		{"model-scope", func(_ *User, _ *Token, _ *billingLaneV1Grant, r *billingLaneV1KeyRequest) {
			r.Model = "forbidden-model"
		}},
		{"group-scope", func(_ *User, _ *Token, _ *billingLaneV1Grant, r *billingLaneV1KeyRequest) { r.Group = "another-group" }},
		{"caller-key", func(_ *User, _ *Token, _ *billingLaneV1Grant, r *billingLaneV1KeyRequest) {
			r.KeyFingerprint = BillingTokenFingerprint("another-key")
		}},
		{"stopped", func(_ *User, _ *Token, g *billingLaneV1Grant, _ *billingLaneV1KeyRequest) { g.Phase = "stopped" }},
		{"lease-expired", func(_ *User, _ *Token, g *billingLaneV1Grant, _ *billingLaneV1KeyRequest) { g.LeaseExpiresAt = 100 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, k, g, owner, r := laneV1KeyFixture()
			tc.mutate(&u, &k, &g, &r)
			budget, err := billingLaneV1CurrentKeyBudget(u, k, g, owner, billingLaneV1GroupAuthority{version: 7}, r, 100)
			require.ErrorIs(t, err, ErrTokenInvalid)
			require.Zero(t, budget)
		})
	}
}

func TestBillingLaneV1KeyBudgetRejectsUnprovenFrozenGroup(t *testing.T) {
	user, token, grant, owner, request := laneV1KeyFixture()
	for _, tc := range []struct {
		name, quote string
		version     int64
	}{
		{"no-database-proof", string(owner.Quote), 0},
		{"new-database-version", string(owner.Quote), 8},
		{"missing-frozen-version", `{"version":1,"group":"paid-test","model":"synthetic-model"}`, 7},
		{"null-frozen-version", `{"version":1,"group":"paid-test","model":"synthetic-model","group_config_version":null}`, 7},
		{"foreign-frozen-group", `{"version":1,"group":"another-group","model":"synthetic-model","group_config_version":7}`, 7},
		{"foreign-frozen-model", `{"version":1,"group":"paid-test","model":"another-model","group_config_version":7}`, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := owner
			candidate.Quote = []byte(tc.quote)
			budget, err := billingLaneV1CurrentKeyBudget(user, token, grant, candidate, billingLaneV1GroupAuthority{version: tc.version}, request, 100)
			require.ErrorIs(t, err, ErrGroupConfigChanged)
			require.Zero(t, budget)
		})
	}
	foreign := owner
	foreign.TokenID++
	budget, err := billingLaneV1CurrentKeyBudget(user, token, grant, foreign, billingLaneV1GroupAuthority{version: 7}, request, 100)
	require.ErrorIs(t, err, ErrGroupConfigChanged)
	require.Zero(t, budget)
}

func TestBillingLaneRuntimeBaselineRequiresQualifiedVersionTwoProof(t *testing.T) {
	user, token, grant, owner, request := laneV1KeyFixture()
	owner.Quote = []byte(`{"version":2,"group":"paid-test","model":"synthetic-model","group_config_version":0}`)
	authority := billingLaneV1GroupAuthority{runtimeBaseline: true}
	budget, err := billingLaneV1CurrentKeyBudget(user, token, grant, owner, authority, request, 100)
	require.NoError(t, err)
	require.Equal(t, 100, budget)
	_, err = billingLaneV1CurrentKeyBudget(user, token, grant, owner, billingLaneV1GroupAuthority{}, request, 100)
	require.ErrorIs(t, err, ErrGroupConfigChanged)
	for _, raw := range []string{
		`{"version":1,"group":"paid-test","model":"synthetic-model","group_config_version":0}`,
		`{"version":2,"group":"paid-test","model":"synthetic-model"}`,
		`{"version":2,"group":"paid-test","model":"synthetic-model","group_config_version":null}`,
		`{"version":2,"group":"paid-test","model":"synthetic-model","group_config_version":1}`,
	} {
		owner.Quote = []byte(raw)
		_, err = billingLaneV1CurrentKeyBudget(user, token, grant, owner, authority, request, 100)
		require.ErrorIs(t, err, ErrGroupConfigChanged)
	}
}

func TestBillingLaneV1DispatchRequiresOriginalHoldNotNewBudget(t *testing.T) {
	user, token, grant, owner, request := laneV1KeyFixture()
	grant.PaidBudget, grant.KeyBudget = owner.SourceHeld, owner.SourceHeld
	grant.PaidAvailable, grant.KeyAvailable = owner.SourceHeld, owner.SourceHeld
	const now = 100
	reserved, err := planBillingLaneV1Reserve(grant, owner, now)
	require.NoError(t, err)
	require.Zero(t, reserved.PaidAvailable)
	require.Zero(t, reserved.KeyAvailable)
	authority := billingLaneV1GroupAuthority{version: 7}
	require.NoError(t, billingLaneV1AuthorizeDispatch(user, token, reserved, owner, authority, request, now))

	_, err = billingLaneV1CurrentKeyBudget(user, token, reserved, owner, authority, request, now)
	require.ErrorIs(t, err, ErrTokenInvalid, "existing hold must not authorize a second reservation")
	require.ErrorIs(t, billingLaneV1AuthorizeDispatch(user, token, grant, owner, authority, request, now), errBillingLaneV1Owner)
	require.ErrorIs(t, billingLaneV1AuthorizeDispatch(user, token, reserved, owner, billingLaneV1GroupAuthority{version: 8}, request, now), ErrGroupConfigChanged)
	revoked := token
	revoked.CacheRevision++
	require.ErrorIs(t, billingLaneV1AuthorizeDispatch(user, revoked, reserved, owner, authority, request, now), ErrTokenInvalid)
	owner.State = "lane_dispatched_v1"
	require.ErrorIs(t, billingLaneV1AuthorizeDispatch(user, token, reserved, owner, authority, request, now), errBillingLaneV1Owner)
}

func TestBillingLaneV1KeyIPRestriction(t *testing.T) {
	u, k, g, owner, r := laneV1KeyFixture()
	authority := billingLaneV1GroupAuthority{version: 7}
	ips := "127.0.0.1\n192.0.2.0/24\n2001:db8::/32"
	k.AllowIps = &ips
	for _, ip := range []string{"127.0.0.1", "192.0.2.14", "2001:db8::1"} {
		r.ClientIP = ip
		_, err := billingLaneV1CurrentKeyBudget(u, k, g, owner, authority, r, 100)
		require.NoError(t, err)
	}
	for _, ip := range []string{"", "garbage", "127.0.0.2", "203.0.113.14"} {
		r.ClientIP = ip
		_, err := billingLaneV1CurrentKeyBudget(u, k, g, owner, authority, r, 100)
		require.ErrorIs(t, err, ErrTokenInvalid)
	}
}
