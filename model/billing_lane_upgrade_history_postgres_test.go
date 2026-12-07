package model

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Existing ordinary owners, their original money evidence and the qualified
// writer epoch predate the funded installation. No historical row is copied
// into a lane, and the original recovery API remains usable in the same DB.
func TestFundedLaneUpgradePreservesOrdinaryHistoryPostgres(t *testing.T) {
	oldType, oldRedis := common.MainDatabaseType(), common.RedisEnabled
	common.SetMainDatabaseType(common.DatabaseTypePostgreSQL)
	common.RedisEnabled = false
	initCol()
	t.Cleanup(func() {
		common.SetMainDatabaseType(oldType)
		common.RedisEnabled = oldRedis
		initCol()
	})
	t.Setenv("BILLING_SHADOW_PROJECTION_ENABLED", "true")
	ctx := t.Context()
	var settled, pending measuredRefundFixture
	var settledBefore, pendingBefore measuredRefundMoneyState
	var settledOwnerBefore, pendingOwnerBefore BillingFinalization
	var policiesBefore []BillingAccountAdmissionPolicy
	var epochBefore string
	f := newFundedLaneRuntimePGFixtureBeforeInstall(t, func(admin *gorm.DB, user User, token Token) {
		previous := DB
		DB = admin
		defer func() { DB = previous }()
		otherUser := user
		otherUser.Id += 10
		otherUser.Username, otherUser.AffCode = "ordinary-upgrade-pending", "ordinary-upgrade-pending"
		otherToken := token
		otherToken.Id += 10
		otherToken.UserId, otherToken.Key = otherUser.Id, strings.Repeat("u", 48)
		require.NoError(t, admin.Create(&otherUser).Error)
		require.NoError(t, admin.Create(&otherToken).Error)
		for _, id := range []int{user.Id, otherUser.Id} {
			require.NoError(t, admin.Exec("INSERT INTO public.billing_account_admission_policies(user_id,enabled,max_pending,max_reserved_quota,revision) VALUES(?,true,4,200,1)", id).Error)
		}
		recovery := BillingSettlementRecovery{Version: 1, AccountOrder: []string{"paid"}, ChannelID: 1, LogExpected: false}
		settled = measuredRefundFixture{owner: BillingFinalization{RequestID: "ordinary-upgrade", UserID: user.Id}, recovery: recovery}
		settled.owner = reserveMeasuredRefundBatchSibling(t, settled, "-settled", token.Id)
		result, err := SettleMeasuredWalletRefund(ctx, settled.owner, 30, recovery)
		require.NoError(t, err)
		require.True(t, result.Applied)
		pending = measuredRefundFixture{owner: BillingFinalization{RequestID: "ordinary-upgrade", UserID: otherUser.Id}, recovery: recovery}
		pending.owner = reserveMeasuredRefundBatchSibling(t, pending, "-pending", otherToken.Id)
		require.NoError(t, RequestRecoverableBillingSettlement(ctx, pending.owner, 60, recovery))
		settledBefore, pendingBefore = settled.money(t), pending.money(t)
		settledOwnerBefore, pendingOwnerBefore = settled.storedOwner(t), pending.storedOwner(t)
		require.Equal(t, BillingSettled, settledOwnerBefore.State)
		require.Equal(t, BillingSettlementReview, pendingOwnerBefore.State)
		require.Positive(t, pendingOwnerBefore.NextRetryAt)
		require.NotEmpty(t, pendingOwnerBefore.SettlementRecovery)
		require.Len(t, settledBefore.Ledger, 2)
		require.Len(t, settledBefore.Operations, 2)
		require.Len(t, settledBefore.Projection, 1)
		require.Len(t, pendingBefore.Ledger, 1)
		require.Len(t, pendingBefore.Operations, 1)
		require.Empty(t, pendingBefore.Projection)
		require.NoError(t, admin.Table("public.billing_account_admission_policies").Order("user_id").Find(&policiesBefore).Error)
		require.NoError(t, admin.Raw("SELECT row_to_json(e)::text FROM newapi_account_admission_control_v1.writer_epoch e").Scan(&epochBefore).Error)
		require.NotEmpty(t, epochBefore)
	}, 0)

	// The shared fixture executes 01 once and then requires its second attempt
	// to refuse. Both installations must preserve every original financial row.
	require.Equal(t, settledBefore, settled.money(t))
	require.Equal(t, pendingBefore, pending.money(t))
	require.Equal(t, settledOwnerBefore, settled.storedOwner(t))
	require.Equal(t, pendingOwnerBefore, pending.storedOwner(t))
	var policiesAfter []BillingAccountAdmissionPolicy
	var epochAfter string
	require.NoError(t, f.admin.Table("public.billing_account_admission_policies").Order("user_id").Find(&policiesAfter).Error)
	require.NoError(t, f.admin.Raw("SELECT row_to_json(e)::text FROM newapi_account_admission_control_v1.writer_epoch e").Scan(&epochAfter).Error)
	assert.Equal(t, policiesBefore, policiesAfter, "existing ordinary policies are adopted without replacement")
	assert.Equal(t, epochBefore, epochAfter, "01 must reuse the exact qualified ordinary writer epoch")
	var malformed int64
	require.NoError(t, f.admin.Table("public.billing_finalizations").Where("source = 'wallet' AND (lane_id_v1 IS NOT NULL OR lane_epoch_v1 IS NOT NULL OR lane_generation_v1 IS NOT NULL OR lane_quote_v1 IS NOT NULL OR lane_token_revision_v1 IS NOT NULL OR lane_user_auth_version_v1 IS NOT NULL OR lane_user_revision_v1 IS NOT NULL)").Count(&malformed).Error)
	require.Zero(t, malformed, "ordinary history must not acquire a lane identity")

	// Check the old financial uniqueness contracts after ALTER TABLE and new
	// triggers. These failed inserts must not alter the retained evidence.
	duplicateOwner := pendingOwnerBefore
	err := DB.Create(&duplicateOwner).Error
	require.Error(t, err)
	var state interface{ SQLState() string }
	require.ErrorAs(t, err, &state)
	require.Equal(t, "23505", state.SQLState())
	duplicateOperation := pendingBefore.Operations[0]
	duplicateOperation.Id = 0
	err = DB.Create(&duplicateOperation).Error
	require.Error(t, err)
	state = nil
	require.ErrorAs(t, err, &state)
	require.Equal(t, "23505", state.SQLState())
	require.Equal(t, pendingBefore, pending.money(t))
	require.Equal(t, pendingOwnerBefore, pending.storedOwner(t))

	// A retained ordinary terminal owner replays through its original API after
	// funded DDL. Enrollment must later preserve this same historical identity.
	replayed, err := SettleMeasuredWalletRefund(ctx, settled.owner, 30, settled.recovery)
	require.NoError(t, err)
	assert.Equal(t, BillingWalletRefundSettlement{}, replayed)
	require.Equal(t, settledBefore, settled.money(t))
	require.Equal(t, settledOwnerBefore, settled.storedOwner(t))
	enroll := func(userID int, revision int) error {
		return f.install("05-enroll-account.sql", fmt.Sprintf("lane_user_id=%d", userID),
			fmt.Sprintf("lane_policy_revision=%d", revision), "lane_max_pending=4", "lane_max_reserved_quota=200")
	}
	require.ErrorContains(t, enroll(pending.owner.UserID, 1), "ordinary outstanding owners")
	var accounts int64
	require.NoError(t, f.admin.Table("newapi_funded_lane_control_v1.accounts").Count(&accounts).Error)
	require.Zero(t, accounts)
	require.Equal(t, pendingBefore, pending.money(t))
	require.Equal(t, pendingOwnerBefore, pending.storedOwner(t))
	require.NoError(t, enroll(settled.owner.UserID, 1))
	require.NoError(t, enroll(settled.owner.UserID, 1), "the same exact enrollment is idempotent")
	require.Error(t, enroll(settled.owner.UserID, 2))
	require.NoError(t, f.admin.Table("newapi_funded_lane_control_v1.accounts").Count(&accounts).Error)
	require.EqualValues(t, 1, accounts)
	require.Equal(t, settledBefore, settled.money(t))
	require.Equal(t, pendingBefore, pending.money(t))
	replayed, err = SettleMeasuredWalletRefund(ctx, settled.owner, 30, settled.recovery)
	require.NoError(t, err)
	assert.Equal(t, BillingWalletRefundSettlement{}, replayed)
	retained, err := ProbeBillingFinalization(ctx, settled.owner)
	require.NoError(t, err)
	require.NotNil(t, retained)
	require.Equal(t, settledOwnerBefore, *retained)
	wrongIdentity := settled.owner
	wrongIdentity.TokenFingerprint = strings.Repeat("f", 64)
	_, err = SettleMeasuredWalletRefund(ctx, wrongIdentity, 30, settled.recovery)
	require.Error(t, err, "existing request-ID replay still verifies the original financial identity")
	require.Equal(t, settledBefore, settled.money(t))
	require.Equal(t, settledOwnerBefore, settled.storedOwner(t))

	// Recover the original non-enrolled account with its persisted amount and
	// policy. This is the existing model recovery transaction, not a rewritten
	// owner, a new funding path, or a shortened retry timestamp.
	ready := pending.storedOwner(t)
	recovery, err := DecodeBillingSettlementRecovery(ready)
	require.NoError(t, err)
	require.Equal(t, pending.recovery, recovery)
	callbacks := 0
	apply := func(tx *gorm.DB) error {
		callbacks++
		refund := ready.PreConsumed - ready.ActualQuota
		ledger, shares, err := CreditWalletRefundTx(tx, LedgerEntry{UserId: ready.UserID, Account: AccountPaid, Reason: LedgerReasonBillingSettle,
			ReferenceType: "relay", ReferenceId: ready.RequestID, RequestId: ready.RequestID,
			IdempotencyKey: fmt.Sprintf("billing:settle_refund:%s:%d", ready.RequestID, refund)}, refund)
		if err != nil {
			return err
		}
		if ledger == nil || ledger.Replayed || len(shares) != 1 || shares[0] != (LedgerShare{Account: AccountPaid, Amount: ready.ActualQuota}) {
			return errors.New("ordinary upgrade recovery lost its original wallet evidence")
		}
		if err := ApplyBillingTokenDeltaTx(tx, &ready, refund); err != nil {
			return err
		}
		return ApplyTaskUsageDeltaTx(tx, ready.UserID, recovery.ChannelID, ready.ActualQuota, 1)
	}
	applied, err := RecoverBillingFinalization(ctx, ready, ready.ActualQuota, recovery, apply)
	require.NoError(t, err)
	require.True(t, applied)
	recoveredMoney, recoveredOwner := pending.money(t), pending.storedOwner(t)
	assert.Equal(t, 940, recoveredMoney.User.QuotaPaid)
	assert.Equal(t, 60, recoveredMoney.User.UsedQuota)
	assert.Equal(t, 1, recoveredMoney.User.RequestCount)
	require.Len(t, recoveredMoney.Keys, 1)
	assert.Equal(t, 940, recoveredMoney.Keys[0].RemainQuota)
	assert.Equal(t, 67, recoveredMoney.Keys[0].UsedQuota)
	require.Len(t, recoveredMoney.Ledger, 2)
	require.Len(t, recoveredMoney.Operations, 2)
	require.Len(t, recoveredMoney.Projection, 1)
	assert.Equal(t, BillingSettled, recoveredOwner.State)
	assert.Zero(t, recoveredOwner.NextRetryAt)
	applied, err = RecoverBillingFinalization(ctx, ready, ready.ActualQuota, recovery, apply)
	require.NoError(t, err)
	assert.False(t, applied)
	assert.Equal(t, 1, callbacks)
	require.Equal(t, recoveredMoney, pending.money(t))
	require.Equal(t, recoveredOwner, pending.storedOwner(t))

	// Complete one funded request in that same upgraded database and return its
	// unused allocation. Other native HTTP/usage tests cover the actual sender;
	// this fixture's dispatch callback is solely a model lifecycle boundary.
	grant := f.grant("ordinary-upgrade-lane")
	funded, err := f.r.FundGrant(ctx, grant, "ordinary-upgrade-funding", 100, time.Now().Add(time.Hour).Unix(),
		FundedLaneV1GrantLimits{MaxPending: 2, MaxReservedQuota: 100})
	require.NoError(t, err)
	require.True(t, funded.Committed)
	owner, quote, body := f.owner(t, grant, "ordinary-upgrade-lane-request")
	_, err = f.r.Reserve(ctx, owner, quote, "127.0.0.1")
	require.NoError(t, err)
	_, attempt, err := f.r.PrepareFencedDispatch(ctx, owner, sha256.Sum256(body), "127.0.0.1")
	require.NoError(t, err)
	require.NoError(t, attempt.SendUntilWritten(ctx, body, func(_ context.Context, frozen []byte, written func(error) error) error {
		if sha256.Sum256(frozen) != sha256.Sum256(body) {
			return errors.New("funded upgrade body changed")
		}
		return written(nil)
	}))
	proof := PaidLaneV1TerminalUsageProof{OutboundDigest: sha256.Sum256(body), TerminalResponseDigest: sha256.Sum256([]byte("upgrade native terminal usage")),
		PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, NativeStream: true}
	_, _, err = f.r.Observe(ctx, owner, proof)
	require.NoError(t, err)
	terminal, err := f.r.Settle(ctx, owner)
	require.NoError(t, err)
	require.True(t, terminal.Committed)
	assert.Equal(t, 15, terminal.Actual)
	projected, err := f.r.ProjectStatistics(ctx, 32)
	require.NoError(t, err)
	assert.Equal(t, 1, projected)
	_, err = f.r.StopGrant(ctx, grant)
	require.NoError(t, err)
	closed, err := f.r.CloseGrant(ctx, grant, "ordinary-upgrade-return", "ordinary-upgrade-funding")
	require.NoError(t, err)
	require.True(t, closed.Committed)
	assert.Equal(t, 85, closed.ReturnedQuota)
	assert.Equal(t, 15, closed.SpentQuota)
	final := settled.money(t)
	assert.Equal(t, 955, final.User.QuotaPaid)
	assert.Equal(t, 45, final.User.UsedQuota)
	assert.Equal(t, 2, final.User.RequestCount)
	require.Len(t, final.Keys, 1)
	assert.Equal(t, 955, final.Keys[0].RemainQuota)
	assert.Equal(t, 52, final.Keys[0].UsedQuota)
	assert.EqualValues(t, 105, final.Channel.UsedQuota)
	replayed, err = SettleMeasuredWalletRefund(ctx, settled.owner, 30, settled.recovery)
	require.NoError(t, err)
	assert.Equal(t, BillingWalletRefundSettlement{}, replayed)
	require.Equal(t, final, settled.money(t), "funded use cannot cause a historical ordinary owner to settle twice")
	require.Equal(t, settledOwnerBefore, settled.storedOwner(t), "original ordinary terminal identity remains readable after lane use")
	require.Equal(t, recoveredOwner, pending.storedOwner(t))
	var originalEvent BillingProjectionEvent
	require.NoError(t, f.admin.First(&originalEvent, "request_id=?", settled.owner.RequestID).Error)
	require.Equal(t, settledBefore.Projection[0], originalEvent)
	var events []BillingProjectionEvent
	require.NoError(t, f.admin.Order("request_id").Find(&events).Error)
	require.Len(t, events, 3)
	bySource := map[string]int64{}
	for _, event := range events {
		bySource[event.Source] += event.ActualQuota
	}
	assert.Equal(t, map[string]int64{"wallet": 90, "lane_paid_v1": 15}, bySource)
}
