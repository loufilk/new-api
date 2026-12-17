# SoleAPI 速度优先计费

基线：`1332f2450b21f01a6db94a83e7d1e7bb05980778`。本分支默认 `BILLING_MODE=speed_first`，目标是将转发延迟与逐请求 PostgreSQL 资金事务分离。实际模型计价表达式、个人倍率和上游用量计价继续沿用现有代码。

im.26 支持全局固定速度优先：显式配置 `BILLING_MODE=speed_first` 和 `BILLING_HOT_SWITCH_ENABLED=false`，所有账户的新请求直接使用速度优先，包括尚未登记的新账户首个请求。历史按账户状态和后台保存的 strict 目标不会阻挡或覆盖这个固定模式。

## 停机交接：先核旧账，再启动任何消费者

**以下是人工放行条件，不是模板自动完成的检查。缺证据就停止。** 同为 im.26 的构建也可能采用不同的计费逻辑。旧事件没有独立的用量来源标记；新版本不会自动纠正已入队的错误估值。旧写入版本不明、来源不可核验、收据冲突或缺失时，不启动可能消费该队列的进程，不盲目重放或删队列。固定 `strict` 仍可消费已有速度队列；不能用切换模式代替核验。

1. **锁定来源。** 核对在用和目标镜像的不可变摘要、源码提交和实际角色，记录生效的 PG 主库、日志库、Redis 实例与 DB、Stream、组、消费者及未完成任务。版本字符串、标签、变量非空、单节点计数都不是证明。备份并在隔离环境确认能恢复，保留原卷、密钥、历史凭证、账户门闩和平台承担旧账记录。停入口，排空请求并确认旧生产者、消费者及任务进程已退出且不会被自动拉起。
2. **核对冻结后的同一时点。** 由获授权的独立只读观察者逐一核对每个命名空间未读消息、全部消费者的待确认列表（PEL）、死信、存量任务、冻结和 PG 事件收据。按事件 ID 核对请求、资金来源、实际用量依据、计价快照和金额，区分未投递、已投递未确认、已提交未确认及已确认未解冻。没有未读不等于没有 PEL，反之亦然；Stream 长度、零 token、已有收据都不能单独证明应扣。怀疑曾裁剪或缺记录也要先查清。来源不明的交人工核实，不允许用新组、新 Stream 或清空冻结绕过；此模板不执行隔离或修账。
3. **核对配置和迁移。** 使用下述角色配置，固定 `BILLING_MODE=speed_first`、`BILLING_HOT_SWITCH_ENABLED=false`；原 combined 继续 combined。所有迁移和运行进程使用相同的已验证应用镜像及数据目标。先核准日志保留策略，再执行一次迁移，校验 PG 事件收据唯一键和统计桶七列冲突仲裁、独立日志库列和权限；只检查列名或 Ping 不够。
4. **验证消费再开放入口。** 在隔离副本上用匹配的运行权限验证建组、实际读取（含空队列）、旧 PEL 接管、重投去重、PG 提交、ACK 和解冻，分别留证。生产交接获批后先在入口关闭时核验真实 worker 与目标消费组的当前读能力、持续读错误、积压和已结回执。不得在生产制造测试扣款。健康探针、`consumer_running`、admin 本机零计数或一次成功读取不能证明结算链路持续可用。未确认就不引流；异常时关入口、保留现场，回退前重新核对在途和已提交事件，不回滚到已知错误的写入者。

历史 strict 数量不再代表固定速度模式下的新请求路径。需要恢复按账户动态切换时，使用[按账户热切换流程](billing-hot-switch.md)完成交接。固定 strict 启动仍保留已有交接门闩的保护条件。

## 请求与结算

1. 通过现有 Key 身份、有效期、IP 和权限认证后，从短缓存取得钱包/订阅余额。普通配置使用本节点已应用版本；通知和三秒巡检更新配置。个人价格和专属分组缓存一秒。
2. 以文本近似 token 数和至多 128k（131,072）个预计输出 token 估算费用。设置 `SPEED_BILLING_OUTPUT_ESTIMATE_TOKENS` 可调整这个上限；请求明确给出较低输出上限时按较低值估算。这个数只用于请求准入，不改写用户给上游的输出上限。输出估价只做数值计价，不生成或遍历 128k 个 token，增加的是冻结额度而不是相应倍数的计算量；低余额账户和同账户高并发更容易触发可用余额不足。设置 `SPEED_BILLING_EXACT_TOKEN_ESTIMATE=true` 可恢复原输入估算器。
3. Redis Lua 原子增加账户及 Key 的在途冻结额。请求 ID 固定，增加预估只补增量；活跃请求不逐项扫描。冻结额不足会拒绝，Redis 故障则按已有正余额视图继续请求并累计 `hold_fail_open`。
4. 请求结束按实际费用形成固定事件 ID，写入 Redis Stream 后返回。XADD 失败执行一次有界数据库直接结算；两种方式均失败时记录请求 ID、金额及 `lost` 指标。
5. Worker 按用户聚合微批，默认每 100ms 或达到 256 条提交。一个用户的批次在同一事务中写入唯一事件凭证、逐请求资金流水、一次钱包更新、Key 用量和 UTC 15 分钟统计桶；渠道总用量在提交后合并更新。付费余额允许为负。
6. 提交成功才 ACK/删除队列记录并释放冻结。相同事件重投通过 PG 主键去重。进程重启先读取自身 pending，再定期接管超时 pending；默认五次失败进入死信队列；当前同用户批次可能按组内最大失败次数提前进入死信，须逐条核对。

长连接按已观测用量更新预估，最终实际用量一次结算。免费模型也生成零金额事件，保证请求次数和 token 汇总。任务与 Midjourney 将原用户、Key、资金来源和固定事件 ID 随任务存储，提交初扣、完成补差和失败退款分别使用固定事件。补差不会再次增加请求次数。

## 统计与展示日志

钱包、Key、请求次数和统计桶在结算事务内更新。展示日志通过独立有界队列批量写入 `LOG_DB`；队列满或日志库故障会计数并丢弃展示日志，完成的账务结算保留。dashboard 合并旧 `quota_data` 和新统计桶；能映射的财务筛选读取 PG 统计，request ID/文本搜索等明细筛选继续使用日志。

默认展示队列 32,768 条、64MiB，批次 512 条、间隔 100ms。原有历史凭证和 outbox 不清除。

**使用 ClickHouse 展示日志时，不能直接套用迁移示例。** 拆分模板缺省或空值会给迁移器传 180 天，根模板未转发 `LOG_SQL_CLICKHOUSE_TTL_DAYS`，应用默认 0。迁移可能修改或移除既有 TTL。先单独核准实际表、列和原有保留规则，与目标 DDL 比较；不一致或未获批准就停止。日志保留不等于账务或审计保留。

用户总桶和事件去重凭证长期保留；带模型、Key、渠道等维度的明细桶保留 24 个 UTC 月。Worker 每小时最多清理 16 批、每批 1,000 条，使用时间索引和有界删除，避免在转发路径执行归档工作。

## 部署配置

### 角色配置与代理入口

- 模板保留原默认 Stream（`newapi:speed:settle:pending`）和组（`settle-workers`）。两个模板都用 Compose 专用的 `NEWAPI_CONFIRMED_SPEED_BILLING_STREAM`、`NEWAPI_CONFIRMED_SPEED_BILLING_GROUP` 传入经核准的有效名称。留空时应用使用默认值。旧模板未转发的同名应用变量即使写入 `.env` 也不会自动启用。逐一复核最终值，特别是 shell 覆盖、镜像自带值及空白字符串。分角色的 gateway、worker 和查询状态及死信的 admin 必须指向同一队列与组。
- combined 保留原 `SPEED_BILLING_CONSUMER`。拆分后只给 worker 设置 `NEWAPI_CONFIRMED_SPEED_BILLING_CONSUMER`，在容器内仍为 `SPEED_BILLING_CONSUMER`，默认 `settle-speed-worker-1`。每个消费者的名称须唯一且重启稳定；不能直接复制同名实例。新变量只传配置，不证明已通过交接。
- gateway、admin 和 worker 使用同一 `USER_GROUP_PRICING_ENABLED`，未设时关闭。后台查价和 worker 渠道巡检也需一致；对照实际个人价和继承价，新请求开关不能用于重算旧任务。
- 仅 admin 接收 3 项 `CUSTOMER_INVOICE_*` 与 4 项 `USDT_*`。开票中心可见不代表能受理，需核对商户范围及钱包手续费换算。即使关闭新单，仍须保留存量订单的[回调配置](usdt-epusdt.md)。迁移器不接收业务变量。受管进程不会自动补读应用 `.env`；不得记录或分享含密钥的渲染结果。
- 不照搬单进程代理。按路由和方法将控制台、开票及 `POST /api/user/usdt/notify` 导向 admin（默认 3001），模型流量导向 gateway（默认 3000），worker（默认 3002）只做内部探测。另验默认首页、SPA、插件路径、网关的 `/pg/chat/completions` 和两个 `GET /dashboard/billing/{subscription,usage}` 例外，以及独立 admin 禁止的直连调度。静态配置不能证明回调可达。

### 分步启动

拆分使用 `soleapi-speed-first.compose.yml`，假定 PG、Redis 和独立日志库已就绪。先完成上述交接，在封闭入口的维护窗口按顺序进行，任一步失败即停：

1. 一次性运行 `docker compose --env-file .env -f ops/upgrade/soleapi-speed-first.compose.yml run --rm migrate`。可用 `SQL_MIGRATION_DSN`、`LOG_SQL_MIGRATION_DSN` 指定专用迁移凭证。核对目标、退出码和实际结构；切勿让旧进程与迁移并行。
2. **只有在确认同一镜像迁移成功、历史事件允许交接后**，才用同一 Compose 项目与配置执行 `up -d --no-deps worker`；此处跳过依赖是为避免重复执行一次性迁移。保持入口关闭，完成消费与恢复核验。
3. 确认 worker 就绪后再执行 `up -d --no-deps gateway admin`。核对角色和业务功能后再引流。直接整体 `up` 会串联迁移、worker 和入口；依赖只提供启动顺序，不是上述交接凭证。新库首次管理员初始化从 admin 的初始设置页面完成。

根模板的全新 PG 示例见 `docker-compose.yml` 顶部；存量 combined 也须先完成交接，使用 `core-im21-migration` profile 的 `new-api-migrate` 作业，再启动 `new-api`，不要以 `--profile ... up` 代替一次性作业。运行角色显式使用 `CORE_IM21_MIGRATION_MODE=serve`，保留 `speed-v1` 给拆分的固定速度模式，`core-v1` 给 strict。未设置受管模式的 combined/master 仍可能自动迁移，不可用作预检查。

示例主库连接预算为 gateway 32、admin 12、worker 32，共 76；独立日志池每进程 8，共 24。主库与日志库共用 PG 实例时合计上限为 100，再为维护和其他服务预留连接。新增实例需要同步重算总预算。

Redis 推荐配置：

```conf
appendonly yes
appendfsync everysec
maxmemory-policy noeviction
```

Stream 默认近似上限 100,000 条。这个上限在持续 10k RPM 时约覆盖十分钟，实际时长随任务补差、流量和消费速度变化。队列裁剪、Redis AOF 故障窗口及数据库回退失败属于本分支接受的扣账误差来源；应观察 backlog、dead_letters、lost、hold_fail_open 和 display_logs 指标。

核心配置：

| 配置 | 默认 | 作用 |
| --- | --- | --- |
| `BILLING_MODE` | `speed_first` | 新请求使用异步计费 |
| `SPEED_BILLING_WORKERS` | 4 | 单进程按用户分配的结算 worker |
| `SPEED_BILLING_BATCH_SIZE` | 256 | 每批最大事件数 |
| `SPEED_BILLING_FLUSH_INTERVAL` | 100ms | 微批最大等待 |
| `SPEED_BILLING_STREAM_MAX_LEN` | 100000 | Redis 队列近似长度上限 |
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
- `POST /api/billing/speed/dead-letters/:id/replay`：仅在人工确认用量依据、金额、去重约束和旧收据一致且获准后处理。保留原事件 ID，防重不代表金额正确。

`BILLING_MODE=strict` 只改变新请求的计费入口。数据库已有速度凭证表时，兼容版本仍启动速度队列消费者；持久化任务继续按自身 v3 快照补差。已有负付费余额可以分次充值归零。关闭进程时，先排空 HTTP/任务生产者，再关闭结算入队和展示日志队列。

ClickHouse 通过独立 `LOG_SQL_DSN` 连接，compose 不自动创建或证明已有 ClickHouse 实例。主库继续保存权威账务和统计桶。控制台「系统设置 → 计费与支付 → 速度计费」显示队列、连接池、日志队列和存储状态；它是应用运维面板。SoleAPI 设计中的 CH 时延分位、多维运营分析和历史重建属于后续分析能力。

## 验收

先完成所有代码，再构建和测试。隔离环境使用 PG 18.6、Redis 8.8.0、开启持久化和 loopback 模拟上游。验收覆盖批量结算、重放、任务补差、负余额充值、Redis 失败回退、展示日志故障和统计读取；固定到达率测试记录热账户 10k RPM、普通账户对照、长流、p95/p99、错误率、队列积压与排空。

本次测量的原始结果及机器资源记录保存在 `ops/qa/soleapi-speed-first`。基线修改进度见 `soleapi-speed-first-baseline-audit.md`。
