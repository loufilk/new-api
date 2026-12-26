package service

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/lifecycle"
)

func StartRuntimeWorkers(group *lifecycle.Group) {
	StartProcessRuntimeWorkers(group, true, common.IsMasterNode)
}

func StartProcessRuntimeWorkers(group *lifecycle.Group, sharedAccounting, masterDuties bool) {
	if sharedAccounting {
		group.Go("support-email-outbox", RunSupportEmailWorker)
	}
	group.Go("node-sync", RunNodeSync)
	group.Go("system-instance-reporter", func(schedule, work context.Context) {
		lifecycle.Periodic(schedule, work, func() time.Duration { return systemInstanceReportInterval }, true, func(context.Context) { reportSystemInstanceWithLog() })
	})
	if !masterDuties {
		return
	}
	startMasterBillingSettlementRecovery(group)
	group.Go("group-transfer-email", RunGroupTransferEmailWorker)
	group.Go("plugin-credential-refresh", func(schedule, work context.Context) {
		lifecycle.Periodic(schedule, work, func() time.Duration { return pluginCredentialScanInterval }, false, func(context.Context) {
			RefreshExpiringPluginCredentials(time.Now())
		})
	})
	group.Go("codex-credential-refresh", func(schedule, work context.Context) {
		lifecycle.Periodic(schedule, work, func() time.Duration { return codexCredentialRefreshTickInterval }, true, runCodexCredentialAutoRefreshOnceContext)
	})
	group.Go("subscription-maintenance", func(schedule, work context.Context) {
		lifecycle.Periodic(schedule, work, func() time.Duration { return subscriptionResetTickInterval }, true, runSubscriptionQuotaResetOnceContext)
	})
	group.Go("auth-artifact-cleanup", func(schedule, work context.Context) {
		lifecycle.Periodic(schedule, work, func() time.Duration { return authArtifactCleanupInterval }, true, func(context.Context) { cleanupAuthArtifacts() })
	})
	group.Go("system-task-runner", RunSystemTaskRunner)
}
