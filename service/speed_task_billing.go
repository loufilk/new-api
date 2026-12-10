package service

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"gorm.io/gorm"
)

var speedUnknownReleases atomic.Uint64

// Keep the old counter for monitoring clients. Unmeasured releases are not
// estimated charges, including when Redis cleanup needs a retry.
func SpeedTaskBillingStatus() map[string]uint64 {
	return map[string]uint64{"unknown_delivery_estimates": 0, "unknown_delivery_releases": speedUnknownReleases.Load()}
}

func speedTaskOperationID(event model.SpeedBillingEvent, operation string) string {
	return "speed:task:" + model.BillingTokenFingerprint(event.EventID+":"+operation)
}

func speedTaskEvent(s *BillingSession, quota int) model.SpeedBillingEvent {
	event := s.speed.event
	event.Quota, event.Hold = quota, s.speed.hold
	event.ModelName, event.Group = s.relayInfo.GetBillingModelName(), s.relayInfo.UsingGroup
	if s.relayInfo.ChannelMeta != nil {
		event.ChannelID = s.relayInfo.ChannelId
	}
	return event
}

func attachSpeedTaskBilling(task *model.Task, event model.SpeedBillingEvent) {
	task.PrivateData.SpeedBilling = &model.SpeedTaskBillingSnapshot{Mode: model.SpeedTaskBillingMode, Event: event}
	task.PrivateData.FinancialVersion = 3
	task.PrivateData.SubmissionAccounted = true
	task.PrivateData.RequestId = event.RequestID
	task.PrivateData.TokenId = event.TokenID
	task.PrivateData.BillingSource = event.FundingSource
	task.PrivateData.SubscriptionId = event.SubscriptionID
	task.PrivateData.SubscriptionQuotaPeriod = event.SubscriptionPeriod
	task.PrivateData.SubscriptionReservedAmount = 0
	// The worker produces account shares after the request has returned.
	task.PrivateData.WalletDebit = nil
}

// Only the task row is written on submit. An ambiguous insert is resolved by
// its task identity without holding or locking the user's wallet.
func persistSpeedTaskRow(ctx context.Context, task *model.Task, omits ...string) (bool, error) {
	if task == nil || !task.HasSpeedBilling() || task.TaskID == "" || task.UserId <= 0 || task.Quota < 0 || task.Quota > common.MaxQuota {
		return false, errors.New("invalid speed task handoff")
	}
	find := func() (*model.Task, error) {
		var existing model.Task
		q := model.DB.WithContext(ctx).Where("user_id = ?", task.UserId)
		if task.ID > 0 {
			q = q.Where("id = ?", task.ID)
		} else {
			q = q.Where("task_id = ?", task.TaskID)
		}
		if err := q.First(&existing).Error; err != nil {
			return nil, err
		}
		if existing.TaskID != task.TaskID || !existing.HasSpeedBilling() || existing.PrivateData.SpeedBilling.Event.EventID != task.PrivateData.SpeedBilling.Event.EventID {
			return nil, errors.New("speed task handoff identity changed")
		}
		return &existing, nil
	}
	if task.ID > 0 {
		existing, err := find()
		if err == nil {
			*task = *existing
			return false, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return false, err
		}
	}
	if err := model.DB.WithContext(ctx).Omit(omits...).Create(task).Error; err != nil {
		if existing, probeErr := find(); probeErr == nil {
			*task = *existing
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (s *BillingSession) persistSpeedTaskBillingLocked(task *model.Task, log *taskSubmissionLog, omits ...string) error {
	if task == nil || task.UserId != s.speed.event.UserID || task.Quota < 0 || task.Quota > common.MaxQuota {
		return errors.New("invalid speed task billing identity")
	}
	if s.refunded {
		return model.ErrBillingFinalized
	}
	event := speedTaskEvent(s, task.Quota)
	markSpeedTaskSubmissionLog(log, event)
	attachSpeedTaskBilling(task, event)
	ctx, cancel := context.WithTimeout(context.Background(), common.SpeedBillingConfigSnapshot().DBTimeout)
	defer cancel()
	applied, err := persistSpeedTaskRow(ctx, task, omits...)
	if err != nil {
		return err
	}
	if !s.taskOwned {
		// The persisted snapshot permits the terminal worker to retry a lost
		// initial enqueue. A queue outage cannot resubmit an accepted model job.
		if err := s.settleSpeedBillingLocked(event.Quota); err != nil {
			logger.LogError(context.Background(), fmt.Sprintf("speed task submit enqueue failed request_id=%s: %v", event.RequestID, err))
		}
		s.taskOwned = true
	}
	log.afterCommit(ctx, applied)
	return nil
}

func persistFreeSpeedTaskBilling(info *relaycommon.RelayInfo, task *model.Task, log *taskSubmissionLog, omits ...string) error {
	event := model.SpeedBillingEvent{EventID: "speed:settle:" + info.RequestId, RequestID: info.RequestId,
		UserID: info.UserId, TokenID: info.TokenId, FundingSource: BillingSourceWallet,
		ModelName: info.GetBillingModelName(), Group: info.UsingGroup, NodeName: common.NodeName, CreatedAt: time.Now().Unix()}
	if info.IsPlayground {
		event.TokenID = 0
	}
	if info.ChannelMeta != nil {
		event.ChannelID = info.ChannelId
	}
	if task.UserId != event.UserID || event.RequestID == "" {
		return errors.New("invalid free speed task identity")
	}
	attachSpeedTaskBilling(task, event)
	markSpeedTaskSubmissionLog(log, event)
	ctx, cancel := context.WithTimeout(context.Background(), common.SpeedBillingConfigSnapshot().DBTimeout)
	defer cancel()
	applied, err := persistSpeedTaskRow(ctx, task, omits...)
	if err != nil {
		return err
	}
	if err := model.EnqueueSpeedBilling(context.Background(), task.PrivateData.SpeedBilling.Event); err != nil {
		markRelayBillingUnknown(info, "speed_enqueue_failed")
		logger.LogError(context.Background(), fmt.Sprintf("free speed task enqueue failed request_id=%s: %v", event.RequestID, err))
	}
	log.afterCommit(ctx, applied)
	return nil
}

// A correction retains the original request and account identity. Only its
// event ID and signed amount differ; the accounting worker owns all wallet,
// subscription, token and usage updates.
func speedTaskCorrection(original model.SpeedBillingEvent, operation string, delta int) model.SpeedBillingEvent {
	event := original
	event.EventID = speedTaskOperationID(original, operation)
	event.Quota, event.Adjustment = delta, true
	event.Hold = model.SpeedBillingHold{}
	event.PromptTokens, event.CompletionTokens = 0, 0
	event.CacheReadTokens, event.CacheCreationTokens = 0, 0
	return event
}

func markSpeedTaskSubmissionLog(log *taskSubmissionLog, event model.SpeedBillingEvent) {
	if log == nil {
		return
	}
	log.params.OperationID = event.EventID
	log.params.BillingMode = common.BillingModeSpeedFirst
	log.params.Other.SetAdmin("accounting_mode", "speed_first")
	log.params.Other.SetAdmin("accounting_event", event.EventID)
	log.params.Other.SetAdmin("accounting_state", "queued")
}

func applySpeedTaskQuota(ctx context.Context, task *model.Task, actualQuota int, refund bool, reason *common.Message, clamps []*common.QuotaClamp) (bool, error) {
	var persisted model.Task
	// Freeze the winning terminal amount before publishing either event. This
	// locks only the task row, never the hot account or the external queue. The
	// existing pending scan can resume a crash between this intent and enqueue.
	if err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		stored, err := model.LoadTaskFinancialTx(tx, task.ID, task.UserId)
		if err != nil {
			return err
		}
		if !stored.HasSpeedBilling() || stored.TaskID != task.TaskID {
			return errors.New("speed task financial identity changed")
		}
		original := stored.PrivateData.SpeedBilling.Event
		if original.UserID != stored.UserId || original.Quota < 0 || original.Quota > common.MaxQuota {
			return errors.New("invalid stored speed task event")
		}
		if stored.PrivateData.FinancialOperationID != "" {
			persisted = *stored
			return nil
		}
		intent := stored.PrivateData.FinancialIntent
		if intent == nil {
			kind := "settle"
			if refund {
				kind = "refund"
			}
			intent = &model.TaskFinancialIntent{Kind: kind, PreviousQuota: stored.Quota, ActualQuota: actualQuota,
				OperationID: speedTaskOperationID(original, "terminal"), Reason: reason}
			if len(clamps) > 0 {
				intent.Clamp = clamps[0]
			}
		} else {
			actualQuota, refund = intent.ActualQuota, intent.Kind == "refund"
			if intent.Reason != nil {
				reason = intent.Reason
			}
			if intent.Clamp != nil {
				clamps = append(clamps, intent.Clamp)
			}
		}
		if (intent.Kind != "settle" && intent.Kind != "refund") || intent.PreviousQuota != stored.Quota ||
			actualQuota < 0 || actualQuota > common.MaxQuota || refund && actualQuota != 0 || refund && stored.Status == model.TaskStatusSuccess {
			return errors.New("invalid speed task terminal amount")
		}
		if stored.PrivateData.FinancialIntent == nil || !stored.SettlementPending {
			stored.PrivateData.FinancialIntent = intent
			stored.SettlementPending, stored.SettlementAttemptedAt = true, time.Now().Unix()
			if err := tx.Model(stored).Select("private_data", "settlement_pending", "settlement_attempted_at").Updates(stored).Error; err != nil {
				return err
			}
		}
		persisted = *stored
		return nil
	}); err != nil {
		return false, err
	}
	if persisted.PrivateData.FinancialOperationID != "" {
		*task = persisted
		return false, nil
	}
	original := persisted.PrivateData.SpeedBilling.Event
	// Submission enqueue and row persistence are deliberately separate. Stable
	// event IDs make this recovery replay harmless after an acknowledged send.
	if err := model.EnqueueSpeedBilling(ctx, original); err != nil {
		return false, err
	}
	delta := actualQuota - original.Quota
	event := speedTaskCorrection(original, "terminal", delta)
	if err := model.EnqueueSpeedBilling(ctx, event); err != nil {
		return false, err
	}
	applied := false
	if err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		stored, err := model.LoadTaskFinancialTx(tx, task.ID, task.UserId)
		if err != nil {
			return err
		}
		if !stored.HasSpeedBilling() || stored.TaskID != persisted.TaskID || stored.PrivateData.SpeedBilling.Event.EventID != original.EventID {
			return errors.New("speed task financial identity changed")
		}
		if stored.PrivateData.FinancialOperationID != "" {
			persisted = *stored
			return nil
		}
		intent := stored.PrivateData.FinancialIntent
		if intent == nil || intent.ActualQuota != actualQuota || intent.PreviousQuota != stored.Quota {
			return errors.New("speed task terminal decision changed")
		}
		previousQuota := stored.Quota
		stored.Quota = actualQuota
		stored.PrivateData.FinancialOperationID = event.EventID
		stored.PrivateData.FinancialActualQuota = actualQuota
		stored.PrivateData.FinancialIntent = nil
		stored.PrivateData.FinancialReviewReason = ""
		stored.SettlementPending = false
		if err := stored.UpdateBillingStateTx(tx, previousQuota); err != nil {
			return err
		}
		persisted, applied = *stored, true
		return nil
	}); err != nil {
		return false, err
	}
	*task = persisted
	if !applied {
		return false, nil
	}
	if delta != 0 {
		logType, logQuota := model.LogTypeConsume, delta
		if delta < 0 {
			logType, logQuota = model.LogTypeRefund, -delta
		}
		other := taskBillingOther(&persisted)
		other.SetAdmin("accounting_mode", "speed_first")
		other.SetAdmin("accounting_event", event.EventID)
		other.SetAdmin("accounting_state", "queued")
		other.SetPublic("pre_consumed_quota", original.Quota)
		other.SetPublic("actual_quota", actualQuota)
		if refund && reason != nil {
			other.SetPublic("reason", reason.Error())
		}
		for _, clamp := range clamps {
			attachQuotaSaturationToOther(other, clamp)
		}
		params := model.RecordTaskBillingLogParams{BillingMode: common.BillingModeSpeedFirst, UserId: original.UserID, LogType: logType, ChannelId: original.ChannelID,
			ModelName: original.ModelName, Quota: logQuota, TokenId: original.TokenID, Group: original.Group,
			Other: other, NodeName: persisted.PrivateData.NodeName, OperationID: event.EventID, RequestID: original.RequestID}
		if report := persisted.PrivateData.RequestPlugins; report != nil {
			params.Username, params.TokenName = report.Username, report.TokenName
		}
		if reason != nil {
			params.Content = []*common.Message{reason}
		}
		model.RecordTaskBillingLog(params)
	}
	return true, nil
}

func (s *BillingSession) applySpeedSubscriptionSupplementLocked(amount int, suffix, purpose string) (bool, error) {
	if amount < 0 || amount > common.MaxQuota || s.speed.event.FundingSource != BillingSourceSubscription {
		return false, errors.New("invalid speed subscription supplement")
	}
	event := speedTaskCorrection(s.speed.event, "subscription:"+suffix+":"+purpose, amount)
	if s.subscriptionSupplements[event.EventID] {
		return false, nil
	}
	if err := model.EnqueueSpeedBilling(context.Background(), event); err != nil {
		markRelayBillingUnknown(s.relayInfo, "speed_enqueue_failed")
		return false, err
	}
	if s.subscriptionSupplements == nil {
		s.subscriptionSupplements = make(map[string]bool)
	}
	s.subscriptionSupplements[event.EventID] = true
	s.relayInfo.SubscriptionPostDelta += int64(amount)
	return true, nil
}

func (s *BillingSession) persistSpeedMidjourneyBillingLocked(task *model.Midjourney) (bool, error) {
	if task == nil || task.UserId != s.speed.event.UserID || task.BillingRequestID != s.speed.event.RequestID ||
		task.Quota < 0 || task.Quota > common.MaxQuota || task.Quota != task.BillingOriginalQuota || s.refunded {
		return false, errors.New("invalid speed Midjourney handoff")
	}
	event := speedTaskEvent(s, task.Quota)
	task.SpeedBilling = &model.SpeedTaskBillingSnapshot{Mode: model.SpeedTaskBillingMode, Event: event}
	task.TokenId, task.BillingAccounted, task.WalletDebit = event.TokenID, true, nil
	// PrepareMidjourneyTaskBilling already verified provider acceptance.
	// A failed insert or lost acknowledgement must keep the accepted quote.
	defer func() {
		if !s.taskOwned {
			if err := s.settleSpeedBillingLocked(event.Quota); err != nil {
				logger.LogError(context.Background(), fmt.Sprintf("speed Midjourney submit enqueue failed request_id=%s: %v", event.RequestID, err))
			}
			s.taskOwned = true
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), common.SpeedBillingConfigSnapshot().DBTimeout)
	defer cancel()
	find := func() (*model.Midjourney, error) {
		var stored model.Midjourney
		q := model.DB.WithContext(ctx).Where("user_id = ? AND billing_request_id = ?", event.UserID, event.RequestID)
		if task.Id > 0 {
			q = q.Where("id = ?", task.Id)
		}
		if err := q.First(&stored).Error; err != nil {
			return nil, err
		}
		if !stored.HasSpeedBilling() || stored.MjId != task.MjId || stored.SpeedBilling.Event.EventID != event.EventID {
			return nil, errors.New("speed Midjourney handoff identity changed")
		}
		return &stored, nil
	}
	applied := true
	if task.Id > 0 {
		stored, err := find()
		if err != nil {
			return false, err
		}
		*task, applied = *stored, false
	} else if err := model.DB.WithContext(ctx).Create(task).Error; err != nil {
		stored, probeErr := find()
		if probeErr != nil {
			return false, err
		}
		*task, applied = *stored, false
	}
	return applied, nil
}

func refundSpeedMidjourneyQuota(ctx context.Context, task *model.Midjourney, reason string) bool {
	var persisted model.Midjourney
	if err := model.DB.WithContext(ctx).Where("id = ? AND user_id = ?", task.Id, task.UserId).First(&persisted).Error; err != nil {
		logger.LogWarn(ctx, "speed Midjourney refund lookup failed: "+err.Error())
		return false
	}
	// Only the terminal FAILURE winner may refund. Queuing a refund while the
	// row is still IN_PROGRESS would race a successful callback before the CAS.
	if !persisted.HasSpeedBilling() || persisted.MjId != task.MjId || persisted.Status != "FAILURE" || persisted.RequiresFinancialReview() {
		return false
	}
	if persisted.Quota == 0 {
		*task = persisted
		return true
	}
	original := persisted.SpeedBilling.Event
	if original.UserID != persisted.UserId || original.Quota < 0 || original.Quota > common.MaxQuota || persisted.Quota != original.Quota {
		return false
	}
	if err := model.EnqueueSpeedBilling(ctx, original); err != nil {
		return false
	}
	event := speedTaskCorrection(original, "midjourney-refund", -original.Quota)
	if err := model.EnqueueSpeedBilling(ctx, event); err != nil {
		return false
	}
	result := model.DB.WithContext(ctx).Model(&model.Midjourney{}).
		Where("id = ? AND quota = ? AND status = ?", persisted.Id, persisted.Quota, "FAILURE").Update("quota", 0)
	if result.Error != nil {
		logger.LogWarn(ctx, "speed Midjourney refund marker update failed: "+result.Error.Error())
		return false
	}
	if result.RowsAffected == 0 {
		var current model.Midjourney
		if err := model.DB.WithContext(ctx).Where("id = ? AND user_id = ?", persisted.Id, persisted.UserId).First(&current).Error; err != nil ||
			!current.HasSpeedBilling() || current.SpeedBilling.Event.EventID != original.EventID || current.Quota != 0 || current.Status != "FAILURE" {
			return false
		}
		*task = current
		return true
	}
	persisted.Quota = 0
	*task = persisted
	if result.RowsAffected == 1 {
		other := model.NewLogOther()
		other.SetAdmin("accounting_mode", "speed_first")
		other.SetAdmin("accounting_event", event.EventID)
		other.SetAdmin("accounting_state", "queued")
		other.SetPublic("task_id", persisted.MjId)
		other.SetPublic("reason", reason)
		model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{BillingMode: common.BillingModeSpeedFirst, UserId: original.UserID, LogType: model.LogTypeRefund,
			ChannelId: original.ChannelID, ModelName: original.ModelName, Quota: original.Quota, TokenId: original.TokenID,
			Group: original.Group, Other: other, OperationID: event.EventID, RequestID: original.RequestID})
	}
	return true
}
