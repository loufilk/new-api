# Speed billing 后端复核与修复记录

日期：2026-12-08。复核基线为 `04791c7f7a5fdbbcb1359d35b5976afc9472bee8`，所属分支为 `feat/soleapi-speed-first-20261208`。本记录覆盖本轮静态审查及代码修复，统一构建、回归和性能结果以本分支的总验收记录为准。

## 已修复问题

| 问题 | 原行为与影响 | 修改 |
| --- | --- | --- |
| 订阅选择提前失败，钱包回退规则不一致 | 只选择第一份尚有余额的订阅；其剩余额小于估价时，即使后续订阅足够也拒绝。多份订阅的钱包回退还使用了任意一份允许即可回退的规则。 | 按既有偏好排列资金候选，过滤余额不足的订阅；Redis 冻结额度导致第一份不足时继续尝试下一份。订阅优先模式仍遵守任意活跃订阅禁止则阻止钱包回退的原政策。首次成功预留后冻结原资金来源。 |
| 异常用量导致整笔账单被拒绝 | 计价金额已有饱和保护，但超出 `MaxQuota` 的上游 token 统计仍传入事件校验，可能导致有效金额无法入队。 | 在写入事件统计时限定非负及最大范围，保留正常金额；文本和 realtime 共用同一转换。 |
| 任务终态并发决定不一致 | 两个观察者能在读取任务后向相同事件 ID 发布不同补差；任务行最后保存的金额可能与先完成的账单不同。发布后更新任务失败也没有保证直接调用已保存恢复意图。 | 先在任务行冻结终态意图，释放任务锁后发布稳定事件；完成标记再次锁定并读取最新任务，保留其他观察字段。发布前后崩溃均由现有 pending 扫描重试同一金额。账户资金仍在异步 worker 批次中更新。 |
| Midjourney 退款先于终态获胜 | 任务尚在运行时可先入退款队列，再用 `status <> SUCCESS` 更新任务；成功回调若在两步之间获胜，已经入队的退款无法撤销。 | 只接受已持久化的 `FAILURE` 终态；普通回调的终态 CAS 保证该状态不会被后续成功观察覆盖。标记 CAS 未更新时重读并确认已退款状态。 |
| Realtime 预留重试重复累计用量 | 已观察到的片段在预留失败后没有保留待处理标记；重试同一片段会再次累加用量与序号。 | 保留待处理片段，重试只重做预留；预留成功才推进序号。成功后的相同大小新片段仍正常累计。终态冻结后拒绝新增片段。 |
| 失效 bonus 来源被回退查询重新使用 | 没有账户 cutover 标记且只有过期或撤销来源时，回退查询去掉了原有有效期和撤销条件。 | legacy 来源初始化成功后直接使用新建来源，不再用无筛选查询读取所有旧来源。 |
| 历史死信错误透出 | 新写入死信已脱敏，读取旧记录时没有再次脱敏。 | 死信列表读取也执行 `MaskSensitiveLogInfo`，覆盖既有错误记录。 |

## 官方任务查询修复的定向移植

参考官方 `0d0d396f` 的任务状态查询方向，将 `GetTimedOutUnfinishedTasks`、`GetAllUnFinishSyncTasks`、`HasUnfinishedSyncTasks` 的排除条件改为四个明确在途状态的 `IN` 条件：`NOT_START`、`SUBMITTED`、`QUEUED`、`IN_PROGRESS`，使现有状态索引可用于筛选。

保留本分支的定制语义：`UNKNOWN` 不进入普通轮询或超时退款；`settlement_pending=true` 由金融恢复队列处理；历史 NULL pending 标记继续允许正常轮询；进度为 100% 但状态仍在途的任务继续轮询。空状态和未识别状态不再被普通轮询误收。以后新增合法在途状态时，需要同步更新这三处允许列表。

## 审查范围

- `model/speed_billing_types.go`：事件校验、缓存、冻结的资金归属、持久收据与统计桶结构。
- `model/speed_billing_hold.go`：Redis 原子冻结、释放、余额快照降级。
- `model/speed_billing_queue.go`：生产者、按账户批次、PEL 恢复、重试、死信、重放和退出排空。
- `model/speed_billing_settle.go`：每账户事务、去重、三类钱包来源、退款归原来源、原 Key、订阅周期和统计投影。
- `model/speed_billing_retention.go`、`model/speed_billing_metrics.go`：明细保留、永久收据和错误计数。
- `service/speed_billing.go`、`service/speed_task_billing.go`：资金偏好、请求预留、结算、退款、任务交接与终态补差。
- `service/billing_realtime.go`、`service/quota.go`、`service/task_billing_commit.go`、`service/task_billing.go`、`service/midjourney.go`、`service/violation_fee.go`：文本、音频、realtime、任务和特殊费用接入。
- `model/task.go`、`model/task_financial_lifecycle.go`、`model/midjourney.go`：任务观察更新、终态竞争和恢复扫描的兼容性。

## 回归用例

本轮新增或扩展以下行为用例，交由总验收阶段统一运行：

- `TestSpeedSessionHasNoRequestReservationPostgres`：异步收费同时接受已截断的异常 token 统计。
- `TestSpeedSessionSubscriptionSelectionPostgres`：第二份订阅、允许钱包回退，以及任意订阅禁止回退。
- `TestSpeedRealtimeRetryKeepsObservedUsageOnce`：预留失败重试不重复观察，新片段仍累计。
- `TestSpeedTaskTerminalDecisionPostgres`：两个真实 PG 事务竞争不同终态金额；事件发布成功、任务标记失败后的重试。
- `TestSpeedMidjourneyRefundRequiresTerminalWinnerPostgres`：未持久化失败观察不发布退款；失败终态成功后可重复恢复。
- `TestSpeedBillingPostgresDoesNotReuseExpiredOrRevokedBonus`：两种失效赠金来源不被重新启用。
- 现有任务状态选择用例：覆盖 UNKNOWN、空值、未识别状态、pending 与 NULL pending。

## 架构取舍和后续迭代

请求阶段继续使用轻量估价、短期余额缓存和 Redis 冻结，结算由异步 worker 按账户提交；本轮修复没有增加请求阶段的钱包事务。实际消费可形成负余额，Redis 故障采用已批准的余额快照降级，队列与持久化同时不可用时保留显式损失计数。

独立的后台吞吐和恢复改进仍可继续：退款先于原始事件到达时的依赖重试、单条异常事件对同账户批次的隔离、队列积压年龄指标、永久收据及账本历史增长治理。这些改进应放在后台处理路径，不增加普通请求的同步校验。
