package model

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/bytedance/gopkg/util/gopool"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type SpeedBillingBatchResult struct {
	Applied    int   `json:"applied"`
	Duplicates int   `json:"duplicates"`
	Quota      int64 `json:"quota"`
}

type speedBillingCommittedUser struct {
	user      User
	events    []SpeedBillingEvent
	tokens    []Token
	tokenUse  map[int]int64
	channels  map[int]int64
	walletUse int64
	reminder  walletQuotaWindow
	result    SpeedBillingBatchResult
}

type speedBillingBonusLot struct {
	LotID       int64
	Available   int
	Outstanding int
	Used        int
}

// SettleSpeedBillingBatch is also the bounded direct fallback when Redis is
// unavailable. Each user gets one transaction and one wallet UPDATE, regardless
// of the number of requests in the batch. No request-stage authority catalog or
// reservation transaction is executed here.
func SettleSpeedBillingBatch(ctx context.Context, events []SpeedBillingEvent) (SpeedBillingBatchResult, error) {
	result := SpeedBillingBatchResult{}
	if DB == nil {
		return result, ErrSpeedBillingUnavailable
	}
	groups := make(map[int][]SpeedBillingEvent)
	for _, event := range events {
		if err := event.normalize(); err != nil {
			return result, err
		}
		// Direct PG fallback and recovered deliveries participate in the same
		// account barrier as a normal enqueue. Existing members are idempotent.
		if err := trackBillingModeSpeedEvent(ctx, event); err != nil {
			return result, err
		}
		groups[event.UserID] = append(groups[event.UserID], event)
	}
	users := make([]int, 0, len(groups))
	for id := range groups {
		users = append(users, id)
	}
	sort.Ints(users)
	channels := make(map[int]int64)
	var errs []error
	for _, userID := range users {
		batch := groups[userID]
		// A task's first spend precedes its adjustment if both were read in the
		// same batch. Across batches a premature refund remains pending.
		sort.SliceStable(batch, func(i, j int) bool {
			return !batch[i].Adjustment && batch[j].Adjustment
		})
		policy := SnapshotWalletQuotaPolicy()
		var committed speedBillingCommittedUser
		started := time.Now()
		err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var err error
			committed, err = settleSpeedBillingUserTx(tx, userID, batch, policy)
			return err
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("speed billing user %d: %w", userID, err))
			continue
		}
		speedBillingCounters.commitNanos.Add(time.Since(started).Nanoseconds())
		speedBillingCounters.lastCommit.Store(time.Now().Unix())
		speedBillingCounters.batchCount.Add(1)
		speedBillingCounters.eventCount.Add(int64(committed.result.Applied))
		speedBillingCounters.applied.Add(int64(committed.result.Applied))
		speedBillingCounters.duplicates.Add(int64(committed.result.Duplicates))
		result.Applied += committed.result.Applied
		result.Duplicates += committed.result.Duplicates
		result.Quota += committed.result.Quota
		for id, quota := range committed.channels {
			channels[id] += quota
		}
		publishSpeedBillingCommit(ctx, committed)
		// Duplicate deliveries also release an old hold left behind by a
		// successful commit whose Redis reply was lost.
		releaseSpeedBillingCommittedHolds(userID, batch)
		releaseBillingModeCommittedEvents(userID, batch)
		// Never put reminder SQL, Redis or delivery on the path to release/ACK.
		if policy.notify != nil {
			committed.reminder.publish(committed.events)
		} else if committed.result.Applied > 0 && policy.legacy != nil {
			if committed.walletUse < 0 {
				gopool.Go(func() { rearmWalletQuotaReminderIfRecovered(userID) })
			} else if committed.walletUse > 0 {
				policy.legacy(committed.user, int64(committed.user.Quota)+committed.walletUse)
			}
		}
	}
	// Channel totals are a derived statistic. Their failure must never retry
	// the acknowledged wallet transaction or keep the user's hold alive.
	if len(channels) > 0 {
		ids := make([]int, 0, len(channels))
		var cases strings.Builder
		args := make([]any, 0, len(channels)*2)
		cases.WriteString("CASE id")
		for id, quota := range channels {
			ids = append(ids, id)
			cases.WriteString(" WHEN ? THEN ?")
			args = append(args, id, quota)
		}
		cases.WriteString(" ELSE 0 END")
		if err := DB.WithContext(ctx).Table("channels").Where("id IN ?", ids).
			UpdateColumn("used_quota", gorm.Expr("used_quota + "+cases.String(), args...)).Error; err != nil {
			speedBillingCounters.failures.Add(1)
			common.SysError("speed billing channel counter deferred: " + common.MaskSensitiveLogInfo(err.Error()))
		}
	}
	return result, errors.Join(errs...)
}

func settleSpeedBillingUserTx(tx *gorm.DB, userID int, events []SpeedBillingEvent, policy WalletQuotaPolicy) (speedBillingCommittedUser, error) {
	out := speedBillingCommittedUser{tokenUse: make(map[int]int64), channels: make(map[int]int64)}
	cols := []string{"id", "quota", "quota_paid", "quota_bonus", "quota_reward"}
	if policy.notify != nil {
		out.reminder.policy = policy
		cols = append(cols, "setting", "email", "deleted_at")
	} else if policy.legacy != nil {
		cols = append(cols, "setting", "email")
	}
	if err := lockForUpdate(tx.Unscoped()).Select(cols).First(&out.user, userID).Error; err != nil {
		return out, err
	}
	if err := normalizeLegacyQuotaTx(tx, &out.user); err != nil {
		return out, err
	}
	ids := make([]string, 0, len(events))
	for _, event := range events {
		ids = append(ids, event.EventID)
	}
	var previous []SpeedBillingReceipt
	if err := tx.Select("event_id").Where("event_id IN ?", ids).Find(&previous).Error; err != nil {
		return out, err
	}
	seen := make(map[string]bool, len(previous)+len(events))
	for _, receipt := range previous {
		seen[receipt.EventID] = true
	}
	var receipts []SpeedBillingReceipt
	for _, event := range events {
		if seen[event.EventID] {
			out.result.Duplicates++
			continue
		}
		seen[event.EventID] = true
		payload, err := common.Marshal(event)
		if err != nil {
			return out, err
		}
		receipts = append(receipts, SpeedBillingReceipt{EventID: event.EventID, RequestID: event.RequestID, UserID: userID,
			TokenID: event.TokenID, ChannelID: event.ChannelID, ModelName: event.ModelName, UseGroup: event.Group, NodeName: event.NodeName,
			PromptTokens: int64(event.PromptTokens), CompletionTokens: int64(event.CompletionTokens), CacheReadTokens: event.CacheReadTokens,
			CacheCreationTokens: event.CacheCreationTokens, Adjustment: event.Adjustment,
			Quota: event.Quota, FundingSource: event.FundingSource, Payload: string(payload), CreatedAt: event.CreatedAt})
		out.events = append(out.events, event)
	}
	if len(receipts) == 0 {
		return out, nil
	}
	// The user lock serializes same-account deliveries. The unique event key
	// catches the improbable cross-account collision before any money changes.
	if err := tx.CreateInBatches(&receipts, 256).Error; err != nil {
		return out, err
	}
	if err := checkSpeedSubscriptionRefunds(tx, userID, out.events); err != nil {
		return out, err
	}
	var lots []speedBillingBonusLot
	if out.user.QuotaBonus > 0 {
		if err := tx.Table("bonus_source_states AS s").Select("s.lot_id, s.available, s.outstanding").
			Joins("JOIN bonus_source_lots AS l ON l.id = s.lot_id AND l.user_id = s.user_id").
			Where("s.user_id = ? AND s.available > 0 AND s.revocation_active = ? AND (l.expires_at = 0 OR l.expires_at > ?)", userID, false, time.Now().Unix()).
			Order("CASE WHEN l.expires_at = 0 THEN 1 ELSE 0 END, l.expires_at, l.id").Scan(&lots).Error; err != nil {
			return out, err
		}
		if len(lots) == 0 {
			var count int64
			if err := tx.Model(&BonusSourceAccount{}).Where("user_id = ?", userID).Count(&count).Error; err != nil {
				return out, err
			}
			if count == 0 {
				var sourceCount int64
				if err := tx.Model(&BonusSourceLot{}).Where("user_id = ?", userID).Count(&sourceCount).Error; err != nil {
					return out, err
				}
				if sourceCount == 0 {
					var last BalanceLedger
					if err := tx.Where("user_id = ?", userID).Order("id DESC").Limit(1).Find(&last).Error; err != nil {
						return out, err
					}
					account := BonusSourceAccount{UserID: userID, CutoverLedgerID: last.Id}
					if err := tx.Create(&account).Error; err != nil {
						return out, err
					}
					lot := BonusSourceLot{UserID: userID, SourceKey: fmt.Sprintf("legacy-bonus:%d", userID), Kind: "legacy_nonexpiring",
						GrantQuota: out.user.QuotaBonus, RefundTerms: "restore_original_expiry"}
					if err := tx.Create(&lot).Error; err != nil {
						return out, err
					}
					if err := tx.Create(&BonusSourceState{LotID: lot.ID, UserID: userID, Available: out.user.QuotaBonus}).Error; err != nil {
						return out, err
					}
					lots = append(lots, speedBillingBonusLot{LotID: lot.ID, Available: out.user.QuotaBonus})
				}
			}
		}
	}
	// Refunds restore the accounts actually charged by the original task;
	// a bonus-paid task cannot turn into withdrawable paid quota by cancelling.
	outstanding := make(map[string]map[LedgerAccount]int)
	var refundRequests []string
	for _, event := range out.events {
		if event.FundingSource == "wallet" && event.Quota < 0 {
			refundRequests = append(refundRequests, event.RequestID)
		}
	}
	if len(refundRequests) > 0 {
		var balances []struct {
			ReferenceID string
			Account     string
			Delta       int
		}
		if err := tx.Model(&BalanceLedger{}).Select("reference_id, account, SUM(delta) AS delta").
			Where("user_id = ? AND reference_type = ? AND reference_id IN ?", userID, "speed_relay", refundRequests).
			Group("reference_id, account").Scan(&balances).Error; err != nil {
			return out, err
		}
		for _, balance := range balances {
			if outstanding[balance.ReferenceID] == nil {
				outstanding[balance.ReferenceID] = make(map[LedgerAccount]int)
			}
			outstanding[balance.ReferenceID][LedgerAccount(balance.Account)] = max(0, -balance.Delta)
		}
	}
	var operations []BalanceLedgerOperation
	var rows []BalanceLedger
	var rowOperations []int
	var allocations []BonusSourceAllocation
	var allocationRows []int
	var bonusRefundRows []int
	lowest := common.MaxWalletQuota
	charged := false
	var usedQuota int64
	var requestCount int64
	var bucketRows = make(map[string]*SpeedBillingUsageBucket)
	type subscriptionKey struct {
		id     int
		period int64
	}
	subscriptions := make(map[subscriptionKey]int64)
	for _, event := range out.events {
		count := int64(1)
		if event.Adjustment {
			count = 0
		}
		usedQuota += int64(event.Quota)
		requestCount += count
		if event.TokenID > 0 {
			out.tokenUse[event.TokenID] += int64(event.Quota)
		}
		if event.ChannelID > 0 {
			out.channels[event.ChannelID] += int64(event.Quota)
		}
		for _, detailed := range []bool{false, true} {
			bucket := SpeedBillingUsageBucket{UserID: userID, BucketAt: event.CreatedAt - event.CreatedAt%900}
			if detailed {
				bucket.TokenID, bucket.ChannelID, bucket.ModelName, bucket.UseGroup = event.TokenID, event.ChannelID, event.ModelName, event.Group
				bucket.NodeName = event.NodeName
				if bucket.TokenID == 0 && bucket.ChannelID == 0 && bucket.ModelName == "" && bucket.UseGroup == "" && bucket.NodeName == "" {
					continue
				}
			}
			key := fmt.Sprintf("%d\x00%d\x00%d\x00%s\x00%s\x00%s", bucket.BucketAt, bucket.TokenID, bucket.ChannelID, bucket.ModelName, bucket.UseGroup, bucket.NodeName)
			if bucketRows[key] == nil {
				bucketRows[key] = &bucket
			}
			b := bucketRows[key]
			b.Quota += int64(event.Quota)
			b.RequestCount += count
			b.PromptTokens += int64(event.PromptTokens)
			b.CompletionTokens += int64(event.CompletionTokens)
			b.CacheReadTokens += event.CacheReadTokens
			b.CacheCreationTokens += event.CacheCreationTokens
		}
		if event.FundingSource == "subscription" {
			subscriptions[subscriptionKey{event.SubscriptionID, event.SubscriptionPeriod}] += int64(event.Quota)
			continue
		}
		if event.Quota == 0 {
			continue
		}
		before := out.user.Quota
		var shares []LedgerShare
		op := ledgerOpDebit
		reason := LedgerReasonBillingSettle
		if event.Quota > 0 {
			left := event.Quota
			bonus := 0
			if event.BonusEligible {
				for i := range lots {
					n := min(left, lots[i].Available-lots[i].Used, out.user.QuotaBonus-bonus)
					if n <= 0 {
						continue
					}
					allocations = append(allocations, BonusSourceAllocation{UserID: userID, LotID: lots[i].LotID,
						ReferenceType: "speed_relay", ReferenceID: event.RequestID, Amount: n})
					allocationRows = append(allocationRows, len(rows))
					lots[i].Used += n
					bonus += n
					left -= n
				}
			}
			if bonus > 0 {
				shares = append(shares, LedgerShare{Account: AccountBonus, Amount: bonus})
			}
			reward := min(left, max(0, out.user.QuotaReward))
			if reward > 0 {
				shares = append(shares, LedgerShare{Account: AccountReward, Amount: reward})
				left -= reward
			}
			if left > 0 {
				shares = append(shares, LedgerShare{Account: AccountPaid, Amount: left})
			}
		} else {
			op, reason = ledgerOpCredit, LedgerReasonTaskRefund
			var original []LedgerShare
			for _, account := range []LedgerAccount{AccountBonus, AccountReward, AccountPaid} {
				if amount := outstanding[event.RequestID][account]; amount > 0 {
					original = append(original, LedgerShare{Account: account, Amount: amount})
				}
			}
			var err error
			shares, err = AllocateWalletRefund(original, nil, -event.Quota)
			if err != nil {
				return out, fmt.Errorf("%w: %w", errSpeedChargeNotRefundable, err)
			}
		}
		out.user.Quota -= event.Quota
		if out.user.Quota > common.MaxWalletQuota || out.user.Quota < -common.MaxWalletQuota {
			return out, errors.New("speed billing wallet range exceeded")
		}
		entry := LedgerEntry{UserId: userID, Delta: event.Quota, Reason: reason, ReferenceType: "speed_relay", ReferenceId: event.RequestID,
			RequestId: event.RequestID, IdempotencyKey: "speed:" + event.EventID}
		if op == ledgerOpCredit {
			entry.Delta = -event.Quota
			entry.CreditShares = append([]LedgerShare(nil), shares...)
		}
		operationIndex := len(operations)
		operations = append(operations, BalanceLedgerOperation{IdempotencyKey: entry.IdempotencyKey, UserId: userID, Operation: string(op),
			OperationSignature: ledgerOperationSignature(entry, op), TotalBefore: before, TotalAfter: out.user.Quota, CreatedAt: event.CreatedAt})
		if outstanding[event.RequestID] == nil {
			outstanding[event.RequestID] = make(map[LedgerAccount]int)
		}
		for _, share := range shares {
			old := out.user.AccountBalance(share.Account)
			delta := -share.Amount
			if op == ledgerOpCredit {
				delta = share.Amount
			}
			switch share.Account {
			case AccountPaid:
				out.user.QuotaPaid += delta
			case AccountBonus:
				out.user.QuotaBonus += delta
			case AccountReward:
				out.user.QuotaReward += delta
			}
			rows = append(rows, BalanceLedger{UserId: userID, Account: string(share.Account), Delta: delta,
				BalanceBefore: old, BalanceAfter: old + delta, TotalBefore: before, TotalAfter: out.user.Quota, Reason: reason,
				ReferenceType: entry.ReferenceType, ReferenceId: entry.ReferenceId, RequestId: event.RequestID,
				IdempotencyKey: entry.IdempotencyKey, CreatedAt: event.CreatedAt})
			rowOperations = append(rowOperations, operationIndex)
			outstanding[event.RequestID][share.Account] -= delta
			if share.Account == AccountBonus && op == ledgerOpCredit {
				bonusRefundRows = append(bonusRefundRows, len(rows)-1)
			}
		}
		out.walletUse += int64(event.Quota)
		if event.Quota > 0 {
			charged = true
			lowest = min(lowest, out.user.Quota)
		}
	}
	if len(operations) > 0 {
		if err := tx.CreateInBatches(&operations, 256).Error; err != nil {
			return out, err
		}
		for i := range rows {
			rows[i].OperationId = operations[rowOperations[i]].Id
		}
		if err := tx.CreateInBatches(&rows, 256).Error; err != nil {
			return out, err
		}
	}
	if len(allocations) > 0 {
		for i := range allocations {
			allocations[i].LedgerID = rows[allocationRows[i]].Id
		}
		if err := tx.CreateInBatches(&allocations, 256).Error; err != nil {
			return out, err
		}
		for _, lot := range lots {
			if lot.Used > 0 {
				if err := tx.Model(&BonusSourceState{}).Where("lot_id = ?", lot.LotID).
					Updates(map[string]any{"available": lot.Available - lot.Used, "outstanding": lot.Outstanding + lot.Used}).Error; err != nil {
					return out, err
				}
			}
		}
	}
	for _, index := range bonusRefundRows {
		row := rows[index]
		entry := LedgerEntry{UserId: userID, Reason: LedgerReasonTaskRefund, ReferenceType: "speed_relay", ReferenceId: row.ReferenceId, RequestId: row.RequestId}
		if err := applyBonusSourceLedgerTx(tx, &out.user, entry, ledgerOpCredit, row); err != nil {
			return out, err
		}
	}
	for key, amount := range subscriptions {
		res := tx.Table("user_subscriptions").Where("id = ? AND user_id = ? AND quota_period = ?", key.id, userID, key.period).
			Where("amount_used + ? >= 0", amount).UpdateColumn("amount_used", gorm.Expr("amount_used + ?", amount))
		if res.Error != nil {
			return out, res.Error
		}
		if res.RowsAffected == 0 {
			if amount < 0 {
				var sub UserSubscription
				if err := tx.Select("quota_period").Where("id = ? AND user_id = ?", key.id, userID).First(&sub).Error; err != nil {
					return out, err
				}
				if sub.QuotaPeriod <= key.period {
					return out, errSpeedChargeNotRefundable
				}
			}
			// A reset creates a new allowance. Late usage is retained in its old
			// receipt and does not consume the user's new period a second time.
			speedBillingCounters.subscriptionPeriodSkips.Add(1)
		}
	}
	if out.user.Quota != out.user.QuotaPaid+out.user.QuotaBonus+out.user.QuotaReward {
		return out, errors.New("speed billing wallet totals disagree")
	}
	if charged && policy.notify != nil {
		out.reminder.prepare(&out.user, int64(lowest), out.walletUse, 0)
	}
	if err := out.reminder.updateWallet(tx.Unscoped().Table("users").Where("id = ?", userID), map[string]any{
		"quota": out.user.Quota, "quota_paid": out.user.QuotaPaid, "quota_bonus": out.user.QuotaBonus, "quota_reward": out.user.QuotaReward,
		"used_quota": gorm.Expr("used_quota + ?", usedQuota), "request_count": gorm.Expr("request_count + ?", requestCount),
	}).Error; err != nil {
		return out, err
	}
	if len(out.tokenUse) > 0 {
		var tokenIDs []int
		var cases strings.Builder
		var args []any
		cases.WriteString("CASE id")
		for id, amount := range out.tokenUse {
			tokenIDs = append(tokenIDs, id)
			cases.WriteString(" WHEN ? THEN ?")
			args = append(args, id, amount)
		}
		cases.WriteString(" ELSE 0 END")
		if err := tx.Unscoped().Select("id", commonKeyCol).Where("user_id = ? AND id IN ?", userID, tokenIDs).Find(&out.tokens).Error; err != nil {
			return out, err
		}
		if err := tx.Table("tokens").Where("user_id = ? AND id IN ?", userID, tokenIDs).Updates(map[string]any{
			"remain_quota": gorm.Expr("remain_quota - "+cases.String(), args...),
			"used_quota":   gorm.Expr("used_quota + "+cases.String(), args...), "accessed_time": time.Now().Unix(),
		}).Error; err != nil {
			return out, err
		}
	}
	buckets := make([]SpeedBillingUsageBucket, 0, len(bucketRows))
	for _, bucket := range bucketRows {
		buckets = append(buckets, *bucket)
	}
	assignments := map[string]any{}
	for _, column := range []string{"quota", "request_count", "prompt_tokens", "completion_tokens", "cache_read_tokens", "cache_creation_tokens"} {
		if tx.Dialector.Name() == "mysql" {
			assignments[column] = gorm.Expr(column + " + VALUES(" + column + ")")
		} else {
			assignments[column] = gorm.Expr("speed_billing_usage_buckets." + column + " + excluded." + column)
		}
	}
	if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_id"}, {Name: "bucket_at"}, {Name: "token_id"},
		{Name: "channel_id"}, {Name: "model_name"}, {Name: "use_group"}, {Name: "node_name"}}, DoUpdates: clause.Assignments(assignments)}).CreateInBatches(&buckets, 256).Error; err != nil {
		return out, err
	}
	out.result.Applied, out.result.Quota = len(out.events), usedQuota
	return out, nil
}

var errSpeedChargeNotRefundable = errors.New("original speed billing charge is not yet refundable")

// Check only requests with new negative subscription adjustments, under the
// same user lock as the receipt insert. The read sees this batch too. Reject
// before committing any receipt or token change; positive supplements are
// independent charges, not extra refundable principal for the original task.
func checkSpeedSubscriptionRefunds(tx *gorm.DB, userID int, events []SpeedBillingEvent) error {
	type principal struct {
		token, sub int
		period     int64
	}
	keys := make(map[string]principal)
	var ids []string
	for _, event := range events {
		if event.FundingSource == "subscription" && event.Quota < 0 {
			keys[event.RequestID] = principal{event.TokenID, event.SubscriptionID, event.SubscriptionPeriod}
			ids = append(ids, event.RequestID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var rows []SpeedBillingReceipt
	if err := tx.Select("event_id", "request_id", "token_id", "adjustment", "quota", "payload").
		Where("user_id = ? AND request_id IN ? AND funding_source = ?", userID, ids, "subscription").
		Find(&rows).Error; err != nil {
		return err
	}
	original := make(map[string]int)
	refunded := make(map[string]int64)
	for _, row := range rows {
		var event SpeedBillingEvent
		if common.UnmarshalJsonStr(row.Payload, &event) != nil || event.UserID != userID ||
			event.EventID != row.EventID || event.RequestID != row.RequestID || event.TokenID != row.TokenID ||
			event.Adjustment != row.Adjustment || event.Quota != row.Quota || event.FundingSource != "subscription" ||
			(principal{event.TokenID, event.SubscriptionID, event.SubscriptionPeriod}) != keys[row.RequestID] {
			return errSpeedChargeNotRefundable
		}
		if !event.Adjustment {
			if _, exists := original[row.RequestID]; exists || row.Quota <= 0 {
				return errSpeedChargeNotRefundable
			}
			original[row.RequestID] = row.Quota
		} else if row.Quota < 0 {
			refunded[row.RequestID] -= int64(row.Quota)
		}
	}
	for id := range keys {
		if refunded[id] <= 0 || refunded[id] > int64(original[id]) {
			return errSpeedChargeNotRefundable
		}
	}
	return nil
}

func publishSpeedBillingCommit(ctx context.Context, committed speedBillingCommittedUser) {
	if len(committed.events) > 0 {
		InvalidateLogStatistics(committed.user.Id)
	}
	// Never mutate shared subscription slices or apply a delta to a
	// snapshot that may already include the committed debit. Subscription
	// commits invalidate this process's immutable snapshot; wallet-only
	// traffic retains its existing bounded hot-account fast path.
	subscriptionChanged := false
	for _, event := range committed.events {
		if event.FundingSource == "subscription" {
			subscriptionChanged = true
			break
		}
	}
	if subscriptionChanged {
		InvalidateSpeedBillingAccount(committed.user.Id)
	} else if len(committed.events) > 0 {
		speedBillingAccounts.Lock()
		if snapshot, ok := speedBillingAccounts.values[committed.user.Id]; ok {
			snapshot.account.Paid, snapshot.account.Bonus, snapshot.account.Reward, snapshot.account.Quota =
				committed.user.QuotaPaid, committed.user.QuotaBonus, committed.user.QuotaReward, committed.user.Quota
			speedBillingAccounts.values[committed.user.Id] = snapshot
		}
		speedBillingAccounts.Unlock()
	}
	if !common.RedisEnabled || common.RDB == nil || len(committed.events) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), common.SpeedBillingConfigSnapshot().RedisTimeout)
	defer cancel()
	_, _ = common.RDB.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		if committed.walletUse != 0 {
			pipe.Eval(ctx, userQuotaDeltaScript, []string{getUserCacheKey(committed.user.Id)},
				-committed.walletUse, committed.user.Id, userCacheSchemaVersion)
		}
		for _, token := range committed.tokens {
			pipe.Eval(ctx, tokenQuotaDeltaScript, []string{getTokenCacheKey(token.Key)},
				-committed.tokenUse[token.Id], token.Id, time.Now().Unix())
		}
		return nil
	})
}
