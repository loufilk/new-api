# SoleAPI 速度优先改造：1332f245 基线核对

核对基线：[`1332f2450b21f01a6db94a83e7d1e7bb05980778`](https://github.com/loufilk/new-api/commit/1332f2450b21f01a6db94a83e7d1e7bb05980778)。下表的状态来自该提交的源码和仓库内已有证据。新分支 `feat/soleapi-speed-first-20261208` 在完成代码后统一执行测试，后续验收结果单独记录。

## 结论

旧建议中的前端修复、图片像素预算、统计缓存、输出预留试点、账务恢复、钱包退款微批、资金分片 runtime v1 和独立分析消费者均已有实现。基线保留逐笔强一致资金状态机：一次 funded 请求仍需 40 条 SQL、5 次 BEGIN、5 次 COMMIT；固定热请求另有 12 次普通配置版本主库读取。分片减少部分余额行竞争，未消除请求依赖数据库事务往返的结构。

此次按明确的速度优先要求，新分支改为快速余额视图、轻量冻结、异步后置实际扣款和独立展示日志。允许异步窗口、失败恢复与展示日志带来误差；实际误差需由新指标和验收证据量化。原先要求逐请求零误差的验收合同不再作为新速度模式的设计前提。

## 一、数据架构意见

| 建议 | 基线进度 | 代码与实际范围 |
| --- | --- | --- |
| 数据库治理和池隔离 | 部分完成 | `pkg/dbpool/pool.go`、`process_role_policy.go`、`runtime.go` 已有主库/日志池、funded 请求/维护池、gateway/admin/worker 职责；集群连接总预算仍由部署配置管理。`ops/upgrade/data/maintenance-readonly.sql` 提供只读检查。 |
| 分解数据库等待 | 部分完成 | `model/wallet_lock_timing.go` 记录 pool+BEGIN、锁查询、callback 和返回耗时。该指标包含网络与执行，未单独测出纯锁等待。 |
| 同事务 outbox | 已有可选实现 | `model/billing_projection.go` 的终态事件固定 request、身份、资金来源、费用、版本和 hash；需启用 `BILLING_SHADOW_PROJECTION_ENABLED`。 |
| 独立 ClickHouse 投影 | 已有候选实现 | `model/billing_projection_delivery.go`、`cmd/billing-projection-exporter` 和 `ops/upgrade/data/clickhouse-projection.sql` 包含追加式原始投影、重放游标和按请求去重/冲突检查。覆盖范围依赖已接入的结算合同。 |
| 普通日志全面异步 | 未完成 | `model/log.go` 的 `createLog` 仍同步 `LOG_DB.Create`；消费日志另查用户隐私设置。funded 专用日志 worker 没有覆盖普通日志入口。 |
| 冷热分离和全量重建 | 未完成 | 已有部分 pending 索引和有限量日志删除，未发现全协议冷热归档、全历史定价证据回填与完整重建流程。 |
| 配置通知及恢复 | 已完成，热读仍重 | `service/node_sync.go` 每 3 秒巡检；`model/group_namespace.go` 使用发布通知；`model/group_config_read.go` 仍在请求多个阶段读取主库版本。 |

## 二、升级分支和灰度意见

| 建议 | 基线进度 | 代码与实际范围 |
| --- | --- | --- |
| 文档搜索和 Key 诊断交互修复 | 已完成 | `4a14a4f9` 涉及的七个前端文件与基线内容一致。该提交虽不是基线祖先，内容已由 `f2c7f691` 源码快照带入。 |
| 图片像素预算 | 已完成 | `relay/requestplugin/media.go` 与 `e779140b` 补丁一致；基线 `media_budget_test.go` 另多 127 行。像素准入约束覆盖所选图片路径。 |
| 用户统计缓存 | 已完成 | `service/log_stat_cache.go` 的历史统计 TTL 为 5 秒、RPM/TPM 为 1 秒；最多 2048 条、32 个构建、每个构建 128 等待者。 |
| 资金正确性独立演进 | 部分完成 | 输出预留、普通结算恢复、账号准入和分片 owner 合同都有实现，各自仍有显式适用范围和配置条件。 |
| 多分片资格化 | 代码已有，容量待验收 | `ops/upgrade/lane-runtime-v1/README.md` 描述 runtime v1 与此前多轮容量失败。`ops/qa/funded-lanes/results/authority-preflight-regressions-20261207.json` 记录 65 个 PG regression PASS，容量验收仍 pending。 |
| 同预算 30 分钟压测、故障注入与回退 | 未形成基线通过结论 | 存在 `ops/qa/core-upgrade`、`ops/qa/funded-lanes` 和分角色/重放/回退工具；基线没有稳定低延迟 10k RPM 的验收通过证据。 |

## 三、热账户、批量结算和分片意见

| 建议 | 基线进度 | 代码与实际范围 |
| --- | --- | --- |
| 缩短热账户占用 | 部分完成 | 有钱包耗时、按账户准入和专用池；发送前后仍要重新确认账号、Key、owner 与权限状态。 |
| 有限批量结算 | 部分完成 | `service/billing_settlement_batch.go` 默认 10ms、4 workers，只覆盖 measured-wallet-refund 合同；请求提交后同步等待，队列满回退逐笔结算。 |
| 有限预算分片 | 已有 runtime v1 | `service/billing_funded_lane_runtime.go`、`model/billing_lane_runtime_v1.go` 支持 paid wallet/有限 Key 预算预拨和原 owner 终态；需要对应 provider 及完整 runtime 身份配置。 |
| 普通客户隔离和稳定低延迟 | 容量待验收 | 池隔离与账户分片没有隔离共享 PG 的 CPU、WAL、I/O；热账户和普通客户都可能受后台查询及权限 SQL 影响。 |

### 为何 1 万 RPM 仍难稳定

1. **事务数量仍随请求线性增长。** Reserve/Prepare/Send/Observe/Settle 分属五个事务。10k RPM 约为每秒 166.7 笔：40 条 SQL 加 10 次事务边界约 8,333 次数据库操作/秒，12 次配置读取另约 2,000 次/秒，尚未计普通鉴权、日志与后台工作。
2. **权限证明留在每个事务中。** `model/billing_lane_runtime_authority_v1.go` 重读 session、guard 目录、角色/函数权限，再调用两个 definer guard 并持 SHARE 锁。1332f245 合并了部分 catalog 往返，核心检查仍在热路径。
3. **历史证据显示池排队。** `profile-pool-waiters-c3a45d1e-20261207.json` 的 5 秒样本有 172 个 SQL pool waiter，20 秒样本有 855 个。这份记录属于 c3a45d1e 历史候选，用于解释结构性压力，不作为 1332f245 新压测成绩。
4. **采样热点包含权限查询。** `sql49-pg-arrival-cost-20261207.json` 将 retired-login 权限 EXISTS 标为测得的服务器执行热点；两个 guard FOR SHARE 平均约 0.05ms。证据不支持把延迟统一归因于余额锁。

## 四、计费和预留意见

| 建议 | 基线进度 | 代码与实际范围 |
| --- | --- | --- |
| 输入与输出估价 | 部分完成 | `service/text_output_reservation.go` 提供 off/observe/enforce 和 scoped pilot；默认 `relay/helper/price.go` 的表达式预扣仍是 `C:0`，`EstimatedCompletionTokens` 为零。 |
| 冻结原 Key、价格与资金来源 | 已有受限实现 | 请求 quote、账务凭证与恢复保留原身份/价格；预留 enforce 对 Gemini、工具/多模态和部分动态表达式有适用限制。 |
| 所有 Key 和实例统一敞口 | 部分完成 | 普通账号准入、funded enrollment、manifest/epoch/owner 已有，但不是全站统一的轻量 Redis 资金视图。 |
| 结算意图和恢复 | 已有受限实现 | `service/billing_settlement_recovery.go` 恢复已知普通文本/钱包合同；未知交付和未接入协议仍需不同终态路径。 |
| 旧版可识别新状态的回退 | 尚未作为基线统一保证 | 原版本需要识别新状态后才可接手；保留历史 owner/凭证不等于具备任意镜像回退能力。 |

## 新分支的接法

速度模式从 `service/billing.go` 和 BillingSession 的 reserve/settle/refund 入口分流，并覆盖 realtime、任务提交和 Midjourney 回调，避免协议专用入口再次进入旧资金状态机。普通配置版本改用本地已应用快照，沿用发布通知和 3 秒巡检。个人费率及专属分组短缓存按用户、数据库和本地配置版本隔离，过期读取失败不继续使用旧授权；Key 过期、IP、停用和撤销检查仍在请求认证中执行。

展示日志通过独立有界队列批量写 LOG_DB/ClickHouse，写入故障只计展示投递指标。速度日志不再写旧 `quota_data` 缓存；财务统计由速度结算事件写入 PG 的 15 分钟 UTC 桶，读取层合并历史数据，避免一笔消费形成两份统计。

基线的 startup admission namespace、funded epoch 和 managed manifest 门禁需要按明确的速度 profile 接法处理。保留已有资金历史和 owner 表，速度模式不靠清除历史负债通过启动。
