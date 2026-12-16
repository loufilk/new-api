# SoleAPI 速度优先计费

基线：`1332f2450b21f01a6db94a83e7d1e7bb05980778`。本分支默认 `BILLING_MODE=speed_first`，目标是将转发延迟与逐请求 PostgreSQL 资金事务分离。实际模型计价表达式、个人倍率和上游用量计价继续沿用现有代码。

im.26 支持全局固定速度优先：显式配置 `BILLING_MODE=speed_first` 和 `BILLING_HOT_SWITCH_ENABLED=false`，所有账户的新请求直接使用速度优先，包括尚未登记的新账户首个请求。历史按账户状态和后台保存的 strict 目标不会阻挡或覆盖这个固定模式。

## 从 im.24/25 直接切换

1. 停止旧版本的 HTTP 入口和任务生产者，完成进程退出后再启动固定速度模式。保留现有 PostgreSQL、Redis、Stream、消费组、稳定的 `SPEED_BILLING_CONSUMER`、密钥及数据卷；停止旧节点以实际进程退出为准。
2. 更新为 im.26，显式设置 `BILLING_MODE=speed_first`、`BILLING_HOT_SWITCH_ENABLED=false`。现有 combined 部署继续使用 combined；分角色部署使用 `NEWAPI_PROCESS_PROFILE=speed-v1`，gateway、admin 和 worker 的共享项保持一致，业务项须按[分角色业务配置](#分角色业务配置)单独注入。按下文部署配置执行迁移并启动服务。
3. 保留历史账户门闩、Redis 成员、结算凭证和平台承担旧账的审计记录。直接切换不执行历史补扣或结案命令；已有速度队列 pending 事件及持久化任务继续按原凭证恢复和去重结算。
4. 核验版本、就绪状态以及后台显示的「全局速度优先」。新请求入口不再登记或扫描账户迁移状态，历史 strict 数量不再代表新请求的运行模式。

需要恢复按账户动态切换时，使用[按账户热切换流程](billing-hot-switch.md)完成交接。固定 strict 启动仍保留已有交接门闩的保护条件。

## 请求与结算

1. 通过现有 Key 身份、有效期、IP 和权限认证后，从短缓存取得钱包/订阅余额。普通配置使用本节点已应用版本；通知和三秒巡检更新配置。个人价格和专属分组缓存一秒。
2. 以文本近似 token 数和至多 128k（131,072）个预计输出 token 估算费用。设置 `SPEED_BILLING_OUTPUT_ESTIMATE_TOKENS` 可调整这个上限；请求明确给出较低输出上限时按较低值估算。这个数只用于请求准入，不改写用户给上游的输出上限。输出估价只做数值计价，不生成或遍历 128k 个 token，增加的是冻结额度而不是相应倍数的计算量；低余额账户和同账户高并发更容易触发可用余额不足。设置 `SPEED_BILLING_EXACT_TOKEN_ESTIMATE=true` 可恢复原输入估算器。
3. Redis Lua 原子增加账户及 Key 的在途冻结额。请求 ID 固定，增加预估只补增量；活跃请求不逐项扫描。冻结额不足会拒绝，Redis 故障则按已有正余额视图继续请求并累计 `hold_fail_open`。
4. 请求结束按实际费用形成固定事件 ID，写入 Redis Stream 后返回。生产者用 Redis 脚本在同一次操作中检查长度并写入。未启用 Redis、队列已满或写入失败时，生产者在配置的数据库超时内直接结算。合并部署和独立网关均在 PostgreSQL 提交后才报告直接结算成功。固定速度模式下，同一账户的并发钱包扣款可以合并，最多每批 `SPEED_BILLING_BATCH_SIZE` 笔。首笔立即执行，各请求等待自己的结算结果。若批次中某笔无效或带头请求先超时，其余请求可以用各自剩余的时间单独提交。直接结算超时后，生产者用原事件 ID 再尝试投递一次。结算和投递都失败时记录请求 ID、金额及 `lost` 指标。
5. Worker 按用户聚合微批，默认每 100ms 或达到 256 条提交。一个用户的批次在同一事务中写入唯一事件凭证、逐请求资金流水、一次钱包更新、Key 用量和 UTC 15 分钟统计桶；渠道总用量在提交后合并更新。付费余额允许为负。
6. 钱包退款缺少足额原扣款时，worker 记录具体失败的事件，并重新提交同批其余记录。只有发生该退款错误的投递会消耗相应的重试次数。提交成功才 ACK/删除队列记录并释放冻结。相同事件重投通过 PG 主键去重。进程重启先读取自身 pending，再定期接管超时 pending；达到重试上限后转入死信队列。死信队列已满时，原消息保留在消费组待确认列表，供后续接管。当前消费者在 Redis 内核对消息归属后转入死信，并同时确认原消息。并发重放同一条死信时，只有一次能将它移入主队列。主队列已满时重放会返回错误并保留死信。

长连接按已观测用量更新预估，最终实际用量一次结算。免费模型也生成零金额事件，保证请求次数和 token 汇总。任务与 Midjourney 将原用户、Key、资金来源和固定事件 ID 随任务存储，提交初扣、完成补差和失败退款分别使用固定事件。补差不会再次增加请求次数。

## 统计与展示日志

钱包、Key、请求次数和统计桶在结算事务内更新。展示日志通过独立有界队列批量写入 `LOG_DB`；队列满或日志库故障会计数并丢弃展示日志，完成的账务结算保留。dashboard 合并旧 `quota_data` 和新统计桶；能映射的财务筛选读取 PG 统计，request ID/文本搜索等明细筛选继续使用日志。

默认展示队列 32,768 条、64MiB，批次 512 条、间隔 100ms。ClickHouse 可沿用已有 `LOG_SQL_DSN`，分角色示例设为 180 天日志保留期。原有历史凭证和 outbox 不清除。

用户总桶和事件去重凭证长期保留；带模型、Key、渠道等维度的明细桶保留 24 个 UTC 月。Worker 每小时最多清理 16 批、每批 1,000 条，使用时间索引和有界删除，避免在转发路径执行归档工作。

## 部署配置

### 分角色业务配置

- gateway、admin 和 worker 使用同一 `USER_GROUP_PRICING_ENABLED`，未设置时关闭。worker 的渠道巡检也会取测试用户的报价；已留存的任务报价不因此重算。migrate 不接收该开关。
- 仅 admin 接收根模板中的 3 项 `CUSTOMER_INVOICE_*` 和 4 项 `USDT_*`。按原有策略提供；留空时仍由应用判定。开票入口默认可见不代表可以申请；缺少商户范围不得受理，钱包手续费另需有效的兑换参数。关闭新充值不等于可移除存量订单的回调配置。不得记录或分享带实际值的渲染结果。
- 此模板只传递配置，不证明可以切换。上线前须独立核验分角色入口与回调、日志库保留期、旧队列计量依据与交接，以及 worker 实际消费就绪；任一未确认时不切换。

### 部署步骤

现有 combined 启动支持新模式。分角色示例见 `soleapi-speed-first.compose.yml`：独立 migrate 作业先完成主库、日志库、速度表和内置权限初始化，然后 worker 承接异步结算和已有后台任务，gateway 承接模型流量，admin 承接控制台。所有服务进程显式使用 `CORE_IM21_MIGRATION_MODE=serve`，只读检查速度表结构，不执行 AutoMigrate；扩容 gateway/admin 不需要数据库 DDL 权限。迁移作业可通过 `SQL_MIGRATION_DSN`、`LOG_SQL_MIGRATION_DSN` 使用专用迁移凭证，运行连接继续使用 `SQL_DSN`、`LOG_SQL_DSN`。

首次部署或更换镜像时先运行 `docker compose --env-file .env -f ops/upgrade/soleapi-speed-first.compose.yml run --rm migrate`，成功后再更新三种服务。新库首次管理员初始化从 admin 的初始设置页面完成。每个 worker 必须使用唯一且重启后稳定的 `SPEED_BILLING_CONSUMER`。`core-v1` 保留给 `BILLING_MODE=strict`；速度模式分角色使用 `speed-v1`。

未设置 managed mode 的 combined/master 保留自动迁移以兼容现有单进程启动。生产切换、旧分片资金排空、模式回退和上游差异说明见 `soleapi-speed-review-20261208.md`。

示例主库连接预算为 gateway 32、admin 12、worker 32，共 76；独立日志池每进程 8，共 24。主库与日志库共用 PG 实例时合计上限为 100，再为维护和其他服务预留连接。新增实例需要同步重算总预算。

Redis 推荐配置：

```conf
appendonly yes
appendfsync everysec
maxmemory-policy noeviction
```

Stream 默认允许保留 100,000 条待处理记录，达到上限时新事件转入数据库直接结算。这个上限在持续 10k RPM 时约覆盖十分钟，实际时长随任务补差、流量和消费速度变化。Redis 在 AOF 同步前发生故障，或队列与数据库均无法写入时，已返回内容的请求仍可能缺少收据。可通过 backlog、dead_letters、lost、hold_fail_open 和 display_logs 指标跟踪。

核心配置：

| 配置 | 默认 | 作用 |
| --- | --- | --- |
| `BILLING_MODE` | `speed_first` | 新请求使用异步计费 |
| `SPEED_BILLING_WORKERS` | 4 | 单进程按用户分配的结算 worker |
| `SPEED_BILLING_BATCH_SIZE` | 256 | 每批最大事件数 |
| `SPEED_BILLING_FLUSH_INTERVAL` | 100ms | 微批最大等待 |
| `SPEED_BILLING_STREAM_MAX_LEN` | 100000 | 主队列与死信队列各自允许追加的长度上限；调低上限后，已有积压继续保留 |
| `SPEED_BILLING_BALANCE_CACHE_TTL` | 5s | 跨节点余额视图最大普通缓存时间 |
| `SPEED_BILLING_OUTPUT_ESTIMATE_TOKENS` | 131072 | 输出费用估价上限；不修改实际发送上游的输出上限 |
| `SPEED_BILLING_HOLD_TTL` | 30m | 异常未释放冻结的到期时间 |
| `SPEED_BILLING_REDIS_TIMEOUT` | 100ms | 冻结/入队超时 |
| `SPEED_BILLING_DB_TIMEOUT` | 5s | 后台批次及直接回退超时 |
| `REDIS_POOL_SIZE` | 128 | 速度模式 Redis 客户端连接上限 |

## 运行观察与恢复

现有管理员认证下提供：

- `GET /api/billing/speed/status`：本进程结算、展示日志、未知任务估值、连接池等待和当前批量设置。`lost` 统计入队与回退同时失败的次数，任务后续重试补记成功后该历史计数仍保留。
- `GET /api/billing/speed/dead-letters?limit=50`：最多 200 条死信。
- `POST /api/billing/speed/dead-letters/:id/replay`：将指定死信重新入队，保留原事件 ID，由 Worker 的唯一凭证防止重复扣费。

`BILLING_MODE=strict` 只改变新请求的计费入口。数据库已有速度凭证表时，兼容版本仍启动速度队列消费者；持久化任务继续按自身 v3 快照补差。已有负付费余额可以分次充值归零。关闭进程时，先排空 HTTP/任务生产者，再关闭结算入队和展示日志队列。

ClickHouse 通过独立 `LOG_SQL_DSN` 连接，compose 不自动创建或证明已有 ClickHouse 实例。主库继续保存权威账务和统计桶。控制台「系统设置 → 计费与支付 → 速度计费」显示队列、连接池、日志队列和存储状态；它是应用运维面板。SoleAPI 设计中的 CH 时延分位、多维运营分析和历史重建属于后续分析能力。

## 验收

先完成所有代码，再构建和测试。隔离环境使用 PG 18.6、Redis 8.8.0、开启持久化和 loopback 模拟上游。验收覆盖批量结算、重放、任务补差、负余额充值、Redis 失败回退、展示日志故障和统计读取；固定到达率测试记录热账户 10k RPM、普通账户对照、长流、p95/p99、错误率、队列积压与排空。

本次测量的原始结果及机器资源记录保存在 `ops/qa/soleapi-speed-first`。基线修改进度见 `soleapi-speed-first-baseline-audit.md`。
