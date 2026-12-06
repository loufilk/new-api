package moneyidentity_test

import (
	"crypto/sha256"
	"strings"
	"testing"

	m "github.com/QuantumNous/new-api/internal/moneyidentity"
	"github.com/stretchr/testify/require"
)

// Source regressions only. No DB, execution authority or production fixtures.
func syntheticKey(t *testing.T, user m.UserID, id, rev int64, fixture string) m.KeyBinding {
	t.Helper()
	k, err := m.BindOriginalKey(user, id, rev, sha256.Sum256([]byte(fixture)))
	require.NoError(t, err)
	return k
}

func TestWalletHeaderHasExactScopeEvenWithoutDetail(t *testing.T) {
	// No detail rows are required or accepted by the header association API.
	// The caller must still classify the amount-independent ordinary identity.
	r := m.Request{User: 7, ID: "request-a", Source: m.WalletSource, Phase: m.Reserve, Step: 1, NoKey: true}
	original, err := m.ForRequest(r)
	require.NoError(t, err)
	h, err := m.AssociateWallet(90, 7, original)
	require.NoError(t, err)
	again, err := m.AssociateWallet(90, 7, original)
	require.NoError(t, err)
	require.Equal(t, h, again)
	r.Step++
	otherStep, err := m.ForRequest(r)
	require.NoError(t, err)
	conflict, err := m.AssociateWallet(90, 7, otherStep)
	require.NoError(t, err)
	require.NotEqual(t, h, conflict, "a new economic step cannot become the original replay identity")
	_, err = m.AssociateWallet(90, 8, original)
	require.ErrorIs(t, err, m.ErrUnattributable)
	for _, id := range []m.LedgerOperationID{0, 90} {
		got, err := m.AssociateWallet(id, 7, m.Scope{})
		require.ErrorIs(t, err, m.ErrUnattributable)
		require.Equal(t, m.WalletAssociation{}, got)
	}
}

func TestRequestScopeRefusesMissingAndAmbiguousAssociations(t *testing.T) {
	valid := m.Request{User: 7, ID: "request-a", Source: m.WalletSource, Phase: m.Settle, Step: 1, Key: syntheticKey(t, 7, 11, 2, "old identity")}
	for _, c := range []struct {
		name string
		edit func(*m.Request)
	}{
		{"empty_id", func(r *m.Request) { r.ID = "" }},
		{"oversized_id", func(r *m.Request) { r.ID = m.RequestID(strings.Repeat("x", 65)) }},
		{"untrusted_whitespace", func(r *m.Request) { r.ID = "a\nb" }},
		{"unknown_step", func(r *m.Request) { r.Step = 0 }},
		{"unknown_phase", func(r *m.Request) { r.Phase = 9 }},
		{"unknown_source", func(r *m.Request) { r.Source = 9 }},
		{"omitted_key_not_explicit", func(r *m.Request) { r.Key = m.KeyBinding{} }},
		{"both_key_and_no_key", func(r *m.Request) { r.NoKey = true }},
		{"cross_user", func(r *m.Request) { r.User = 8 }},
		{"wallet_with_subscription", func(r *m.Request) { r.SubscriptionID = 17 }},
		{"subscription_without_period", func(r *m.Request) { r.Source = m.SubscriptionSource; r.SubscriptionID = 17 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := valid
			c.edit(&r)
			got, err := m.ForRequest(r)
			require.ErrorIs(t, err, m.ErrUnattributable)
			require.Equal(t, m.Scope{}, got)
		})
	}
}

func TestIndependentKeyMoveMaintainsOriginalOwner(t *testing.T) {
	old := syntheticKey(t, 7, 11, 2, "old identity")
	r := m.Request{User: 7, ID: "request-a", Source: m.SubscriptionSource, Phase: m.Refund, Step: 2,
		Key: old, SubscriptionID: 91, OriginalPeriod: 12}
	s, err := m.ForRequest(r)
	require.NoError(t, err)
	_, err = m.AssociateWallet(91, 7, s)
	require.ErrorIs(t, err, m.ErrUnattributable, "a subscription owner is not a root-wallet debit or return")
	_, err = m.AssociateKey(17, old, s)
	require.NoError(t, err)
	for _, wrong := range []m.KeyBinding{syntheticKey(t, 7, 12, 2, "old identity"), syntheticKey(t, 7, 11, 3, "old identity"),
		syntheticKey(t, 7, 11, 2, "different identity"), syntheticKey(t, 8, 11, 2, "old identity"), {}} {
		got, err := m.AssociateKey(17, wrong, s)
		require.ErrorIs(t, err, m.ErrUnattributable)
		require.Equal(t, m.KeyAssociation{}, got)
	}
	zero, err := m.BindOriginalKey(7, 11, 2, [sha256.Size]byte{})
	require.ErrorIs(t, err, m.ErrUnattributable)
	require.Equal(t, m.KeyBinding{}, zero)
}

func TestRechargeIdentityIsUnrelatedEvenWhenIDsCoincide(t *testing.T) {
	key := syntheticKey(t, 7, 11, 2, "old identity")
	business := m.Business{User: 7, Source: m.PaymentRecharge, Event: "common-123"}
	topup, err := m.ForBusiness(business)
	require.NoError(t, err)
	s, err := m.ForRequest(m.Request{User: 7, ID: "common-123", Source: m.WalletSource, Phase: m.Refund, Step: 1, Key: key})
	require.NoError(t, err)
	l := m.Lane{User: 7, Grant: "common-123", Funding: "receipt", Epoch: 1, HolderGeneration: 3, Key: key, Purpose: m.CloseLane}
	lane, err := m.ForPaidLane(l)
	require.NoError(t, err)
	require.NotEqual(t, topup, s)
	require.NotEqual(t, topup, lane)
	topupHeader, err := m.AssociateWallet(8, 7, topup)
	require.NoError(t, err)
	closeHeader, err := m.AssociateWallet(8, 7, lane)
	require.NoError(t, err)
	require.NotEqual(t, topupHeader, closeHeader)
	_, err = m.AssociateKey(10, key, topup)
	require.ErrorIs(t, err, m.ErrUnattributable)
	business.Key = key
	_, err = m.ForBusiness(business)
	require.ErrorIs(t, err, m.ErrUnattributable)
	business.Source = m.AdministratorKeyAdjustment
	keyAdmin, err := m.ForBusiness(business)
	require.NoError(t, err)
	_, err = m.AssociateWallet(8, 7, keyAdmin)
	require.ErrorIs(t, err, m.ErrUnattributable)
	_, err = m.AssociateKey(10, key, keyAdmin)
	require.NoError(t, err)
	business.Source = 99
	_, err = m.ForBusiness(business)
	require.ErrorIs(t, err, m.ErrUnattributable)
}

func TestLaneIdentityRetainsOldGrantAndSeparatePurpose(t *testing.T) {
	key := syntheticKey(t, 7, 11, 2, "old identity")
	l := m.Lane{User: 7, Grant: "lane", Funding: "transfer-1", Epoch: 1, HolderGeneration: 1, Key: key, Purpose: m.FundLane}
	fund, err := m.ForPaidLane(l)
	require.NoError(t, err)
	l.Purpose = m.CloseLane
	close, err := m.ForPaidLane(l)
	require.NoError(t, err)
	require.NotEqual(t, fund, close)
	for _, change := range []func(*m.Lane){func(l *m.Lane) { l.Funding = "transfer-2" }, func(l *m.Lane) { l.Epoch++ }, func(l *m.Lane) { l.HolderGeneration++ }} {
		other := l
		change(&other)
		identity, err := m.ForPaidLane(other)
		require.NoError(t, err)
		require.NotEqual(t, close, identity)
	}
	for _, change := range []func(*m.Lane){func(l *m.Lane) { l.Key = m.KeyBinding{} }, func(l *m.Lane) { l.HolderGeneration = 0 },
		func(l *m.Lane) { l.Funding = "looks:like:old:reason" }, func(l *m.Lane) { l.Purpose = 99 }} {
		other := l
		change(&other)
		identity, err := m.ForPaidLane(other)
		require.ErrorIs(t, err, m.ErrUnattributable)
		require.Equal(t, m.Scope{}, identity)
	}
}
