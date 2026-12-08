# 速度计费：升级兼容、SoleAPI 差距与官方版本核对

核对日期：2026-12-08。代码基线为 `1332f2450b21f01a6db94a83e7d1e7bb05980778`，本轮开始时分支为 `feat/soleapi-speed-first-20261208@04791c7f7a5fdbbcb1359d35b5976afc9472bee8`。本报告记录源码结论和本轮修复；统一构建、PG/Redis 回归和 UI 实测以本轮 QA 记录为准。

## 1. 主要结论

新请求的速度路径已经把同步钱包预扣移到 Redis 临时冻结与异步 PG 结算，旧 funded 预拨分片不再是提高吞吐的首选。应继续保留原资金历史、任务归属、幂等事件、恢复工具、连接预算和优雅排空，把新容量治理放在结算微批、工作队列、后台查询隔离和统计归档上。

本轮发现并修复了启动中的具体兼容问题：原代码会让 gateway/admin 无条件迁移速度表，且 speed 模式没有遵守 `CORE_IM21_MIGRATION_MODE=serve` 的免 DDL 启动语义。现在显式 migrate 作业准备主库、日志库、速度表及默认权限；serve 进程只打开数据库并读取速度表结构。既有普通 combined/master 启动仍支持自动迁移。

从生产切换需要先分清普通严格账务与已启用 funded runtime 两种现状。普通账务可按停新流量、排空、迁移、启 worker、启 gateway/admin 的顺序切换；已有 funded 资金必须由原兼容 owner 先处理在途并归还剩余预算。速度模式不会自动把旧分片预算变成可用钱包余额，也不会接管旧分片身份。

## 2. 本轮启动修复

| 问题 | 修复 | 直接效果 |
| --- | --- | --- |
| 每个速度节点均调用 `MigrateSpeedBilling` | 新增 `model.InitSpeedDatabases`，分开迁移与运行池初始化 | 网关/admin 扩容不再争抢 DDL，也不再需要表所有者权限 |
| speed 忽略 managed serve 的初始化语义 | `CORE_IM21_MIGRATION_MODE=serve` 只读检查已准备表 | 原有专用运行数据库账户可以继续按 DML 权限部署 |
| 只检查表存在不足以发现旧列结构 | `CheckSpeedBillingSchema` 选择全部映射列并 `LIMIT 0` | 缺列在接流量前报错，提示先跑当前镜像 migrator |
| 新 split worker 只读 authz 空表 | 显式 migrator / 自动迁移 master 准备现有默认策略 | 首次部署的管理台具有正常角色策略；运行角色只加载 |
| `core-v1` 可意外进入默认 speed 模式 | 明确 `core-v1` 搭配 strict，speed 分角色使用 `speed-v1` | 避免旧 profile 名称掩盖不同 worker/DB 初始化合同 |
| 默认 speed 下 `funded-lane` CLI 会跳过命令执行分支 | 启动时直接提示需要 strict 及原兼容配置 | 维护命令不会误变成常驻服务 |

相关实现：`main.go`、`process_role_policy.go`、`model/main.go`、`model/speed_startup.go`。新增 PostgreSQL 回归覆盖只读 schema 检查和缺列升级识别。数据库架构检查只发生在启动阶段，没有加入逐请求账务检查。

分角色配置见 `soleapi-speed-first.compose.yml`：一次性 migrate 作业成功后启动 worker，worker ready 后启动 gateway/admin。迁移连接可单独设置 `SQL_MIGRATION_DSN` 和 `LOG_SQL_MIGRATION_DSN`，运行连接继续使用各自的 `SQL_DSN` 与 `LOG_SQL_DSN`。新建表的运行账户 SELECT/INSERT/UPDATE/DELETE 和序列权限由部署的数据库授权管理，迁移程序不扩大运行账户权限。

## 3. 对照 SoleAPI 原设计的完成度

依据用户提供的 FA-DD-014《数据面网关详细设计书》§4.6、§4.9—4.10、§5.1，以及 FA-DD-015《用量统计详细设计书》§2.3、§4.9—4.11。以下是设计比较，不把设计书中的内部实现声明当作此分支的运行证据。

| 能力 | SoleAPI 设计 | 当前分支与下一步 |
| --- | --- | --- |
| 请求资金路径 | 短余额视图、Redis 在途估价、结算后扣 PG | 已接入 speed 路径；保留既有实际表达式价格、个人倍率及原 Key 归属 |
| 输出估价 | 设计采用最多 4096 输出 token 的期望值估算 | 按本次要求改为默认 128k（131072）；较低的明确请求上限仍可降低估价，实际发送上游的上限保持原请求语义 |
| 模型能力参与估价 | 文本还取模型 `max_output_tokens` 与请求上限的较小值 | 当前 helper 取请求上限与全局估价上限；模型目录已有 `MaxOutputTokens` 字段，尚未接入此热路径。后续应通过现有内存快照查询降低小输出模型的过度冻结，不增加逐请求 SQL |
| 异步结算 | Redis Stream、稳定 consumer、PEL 回收、PG 主键兜底、负余额 | 已实现这些核心机制，使用 PG 事件凭证作为持久去重依据 |
| 异步任务扣费时机 | 视频提交只冻结，完成后首次扣费；冻结随上游任务 ID 保留到终态 | 当前保留 NewAPI 的提交估值扣款与终态补差，两次金额处理均交给异步 worker。`service/speed_task_billing.go` 在保存任务后发布原估值事件，终态固定金额后再发布差额事件；这是当前保留的业务兼容差异 |
| 热账户写入 | 逐请求流水、每用户每批一次钱包变动 | 已实现用户微批；进一步容量优化应测批次大小、排空和不同账户公平性 |
| Redis 故障 | 准入偏宽，结算入队失败直写 PG，双失败记录丢账 | 已采用同方向，误差与失败由运行指标记录 |
| 展示日志 | 旁路批量写 CH，日志失败不阻塞已提交账务 | 已有独立有界队列写 `LOG_DB`，支持 CH；当前策略接受队列满或批次失败的展示缺口 |
| 统计基础 | PG 15 分钟 UTC 桶，金额与扣费同事务 | 已实现总桶、带维度桶及历史 `quota_data` 合并；统计不依赖 CH 展示投递成功 |
| 明细桶保留 | 单独明细表按月分区，保留 24 个月；总桶永久 | 当前总桶/明细在同一表，明细通过索引和小批 DELETE 维护；尚未做到月分区、预建分区和 O(1) 淘汰 |
| 财务维度 | PG 保留用户、Key、模型，更多运营维度走 CH | 当前 PG 还含渠道、组、节点维度，便于沿用已有控制台筛选，但会增加桶数量；后续应按真实基数控制维度扩张 |
| 时区 | 读侧按用户 IANA 时区重排 UTC 桶 | 底层 UTC 桶已具备条件；完整用户时区、环比、热力图和单日小时图仍要核对前端接口口径 |
| CH 时延与运营分析 | 成功请求时延分位、首字样本、多维 analyze/pivot；财务与运营估算分别标注 | 现有日志查询可用；尚无与设计等价的 CH perf/analyze/pivot 专属接口和分析页 |
| 历史重建 | CH 去重后按原记账金额逐日替换聚合；不重算售价、不改钱包 | 旧 projection exporter 是另一条可选投影链，未形成 speed 模式完整的受控重建工作流 |
| 可观测面板 | 运行队列、死信、明细投递与异常运行状态 | 本轮新增速度计费运维页和全局队列/脱敏存储状态；后续增加跨实例进程指标汇总与告警导出 |

### 输出估价改为 128k 的影响

输出估算把一个数字交给既有计价表达式，不会生成、分词或遍历 131072 个输出 token。输入依旧走轻量估算，所以正常计价表达式的计算量不会随上限从 4096 增长为 32 倍。变化最大的地方是准入冻结：同一输出单价下，未声明较低上限的请求最多多冻结约 32 倍输出费用，低余额账户和热账户高并发更容易被可用余额门槛拒绝。

例如只考虑输出费用，若每百万输出 token 售价为 10 个计价单位，4096 的输出估价约为 0.04096，131072 约为 1.31072；100 个同时在途请求的输出估价合计分别约为 4.096 和 131.072。实际还要叠加输入、多模态和原表达式规则。此数是准入估价，最后仍按实际用量结算。

新配置 `SPEED_BILLING_OUTPUT_ESTIMATE_TOKENS` 允许调整估价上限。它与“模型能输出多少”“请求发给上游的 `max_tokens` / `max_output_tokens`”是不同参数。旧 QA 记录中的 4096 是当次测试配置，历史证据保留原样。

### 后续优先级

1. 本轮 128k/并发准入、任务恢复和 schema 定向回归已完成，见 §8；UI 验收以同目录关联的浏览器记录为准。后续部署验收继续覆盖独立 DML 账户与完整分角色迁移/启动流程。
2. 通过已加载的模型能力快照限制估价，减少 128k 默认值对小输出模型的无谓冻结；对多模型、多 Key、长流和后台查询测量 PG 桶基数、消费者排空与队列年龄，将容量样本扩展到目标持续时间。
3. 将 PG 总桶与明细桶拆开，为明细做月分区、提前建分区、默认分区报警和过期分区淘汰；迁移保留现有总计。
4. 补齐 CH 时延分位和多维运营分析，明确页面上财务统计与观测样本的区别；再提供只操作聚合、不改钱包的试运行/正式重建流程。
5. 汇总多实例结算与日志进程指标，增加基于 backlog 年龄、死信、lost、日志失败和余额负债的阈值告警。
6. 如需将异步任务扣费时机完整对齐 SoleAPI，单独调整提交、冻结归属转移和完成扣费合同，并覆盖失败释放与重启恢复；这项业务变更不作为当前请求热路径升级的前置条件。

这里保留有限误差与可用性优先的取舍，不重新引入每请求 PG 预扣/差额退款，也不以 CH 停机为由回滚已提交消费。

## 4. 旧分片设计的保留边界

| 旧设计 | 处理 |
| --- | --- |
| gateway/admin/worker 职责及独立连接预算 | 保留。它们隔离工作量，帮助限制后台查询和结算竞争 |
| 逐请求稳定 ID、原 Key/价格/资金来源、任务状态 | 保留。它们使重放、补差、售后和统计可解释 |
| 幂等凭证、已知终态恢复、固定事件补差 | 保留，主要放在结算和恢复侧 |
| 请求排空、worker 排空、重启接管 | 保留，配合稳定 consumer 和 PEL 回收 |
| 已建立的 funded grants/returns/usage/settlement/projection 表 | 保留历史及原恢复工具；直到旧资金排空与保留期管理完成 |
| PG 预算预拨给 16/32 个钱包 lane | 新速度请求不再使用；当前架构先通过用户微批减少同账户写次数 |
| 每次 Reserve/Prepare/Send/Observe/Settle 的数据库权限目录、epoch/owner 确认 | 从 speed 热路径退出；原 legacy owner 恢复仍使用自身合同 |
| 严格逐笔预留、补足后才派发、未知就冻结到人工确认 | 不作为 speed 新请求准入标准；沿用轻量估价、超时冻结及已接受的误差策略 |

`model/billing_lane_runtime_v1.go` 与 `ops/upgrade/lane-runtime-v1/` 仍存在，是为了识别、排空和解释旧资金。保留这些代码不要求继续给新请求分配 funded lanes。

## 5. 生产切换顺序与恢复

后续 `im.24` 增加[不停机后台热切换](billing-hot-switch.md)：兼容 strict 节点持续接单，后台在账户旧责任完成后切换代次。该协议补齐共同准入交接、请求模式固定和节点确认后，可替代普通 strict 部署的整站停新流量步骤。下面保留 `im.23` 固定模式升级方式，以及未启用热切换协议时仍需遵守的资金交接要求。

### 5.1 普通严格模式生产库

1. 使用生产副本检查本镜像迁移、权限和旧任务样本。保留现有价格、Key、钱包、任务和统计数据。
2. 在入口停止向旧实例派发新请求，给既有流式请求、任务提交与同步退款排空时间。
3. 用迁移账户运行当前镜像的 `BILLING_MODE=speed_first CORE_IM21_MIGRATION_MODE=migrate`，不设置独立运行 profile；迁移成功后再开 serve 节点。
4. 运行账户获得新速度表的必要 DML 权限；独立 CH 由日志迁移账户准备 logs/audit_logs 与 TTL，运行日志账户只需正常写入/读取能力。
5. 先启动 worker，再启动 gateway/admin。共享相同数据库、Redis Stream/group、会话/加密密钥和已有价格配置；每个 worker 使用唯一而稳定的 consumer 名称。
6. 查看运行页中的队列和失败计数，用普通账户和热账户验证调用、消费、Key 用量、充值后负余额恢复及日志。

新旧版本同一账户随机混跑会让旧预扣与新缓存/冻结看到不同的在途口径，不作为本次默认升级步骤。需要分批切换时，按账户把新请求固定到一套入口，已有任务和凭证继续交给其兼容 worker 处理。

### 5.2 已启用 funded runtime 的生产库

先使用原本已资格化的维护路径停止分片新准入，处理该 owner 的在途请求、未知结果和终态，再返还未使用预算。检查 `billing_lane_grants_v1.phase`、`held`、`open_requests`、`paid_available` / `key_available` 以及 `billing_finalizations` 的 `lane_*` 非终态。

返还完成的 grant 应为 drained，held/open_requests 为零，剩余可用预算已通过原 return 记录回到其原钱包/Key；spent 和既有流水仍保留。速度 migrator 不删除、不重写 lane 表，也不会自动把旧 unknown 请求当成完成。原 funded CLI 显式使用 `BILLING_MODE=strict` 及原 runtime manifest；它仍受原数据库、账户、二进制和代次绑定约束。

这一步的目标是让账户持有的旧资金权利有明确归宿。不能把删除旧表、清空冻结或覆盖数据库作为切换方式。

### 5.3 关闭速度模式

使用本分支的兼容镜像切换新请求为 strict，并保留速度表、Redis 队列和 v3 任务快照。已有速度表时兼容消费者继续处理队列，任务按原固定事件完成补差；先观察队列与任务排空，再调整 worker 配置。

`speed-v1` profile 只支持速度模式。需要 strict 分角色时按 `core-v1` 原 managed serve 流程准备配置与迁移；也可先使用兼容 combined 入口。直接换回不识别 speed 事件/v3 任务/负余额行为的旧镜像，会使新数据失去对应恢复路径。数据库保留升级后新增写入，不以旧备份覆盖。

## 6. ClickHouse 与独立面板的实际状态

代码已支持：独立 `LOG_SQL_DSN`、ClickHouse logs/audit_logs DDL、日志池预算、可配置日志 TTL、speed 展示日志异步批量写。独立 CH 连接设置后，展示日志写 CH，PG 继续承担钱包与权威统计桶。

compose 只连接已有 PG/Redis/可选日志库，没有内置 ClickHouse 或 Grafana 服务。未配置 `LOG_SQL_DSN` 时 `LOG_DB` 与主库共用；运行页会显示实际后端。仓库配置和以前的 PG/Redis 压测不构成“已在生产部署 CH”的证据，生产现状以实际环境配置和读写结果为准。

本轮控制台新增「系统设置 → 计费与支付 → 速度计费状态」（`/system-settings/billing/speed`）作为超级管理员可见的独立运维分区，提供队列、死信、进程指标和存储状态。对应 API 在服务端要求管理员权限；使用个人访问令牌时，读取还须具有 `billing:read`，重放须具有 `billing:write`。已有调用日志页面继续显示明细。CH 专用的时延分析、供应商成本/利润、多维透视和历史重建不是这个运行面板的功能，需按 §3 的后续计划建设。

旧 `cmd/billing-projection-exporter` 和 `ops/upgrade/data/clickhouse-projection.sql` 对应严格账务的可选 outbox 投影；speed 展示日志的旁路投递是另一条链，不能用旧投影工具的存在宣称 speed 明细已经具备全量重建。

## 7. 是否对齐官方 NewAPI 最新版本

2026-12-08 从官方 GitHub API 和 Git ref 核实，`QuantumNous/new-api` 的 main 最新是 [`6e40d9a639ff048ac4e0ac6634b724a8c16215cb`](https://github.com/QuantumNous/new-api/commit/6e40d9a639ff048ac4e0ac6634b724a8c16215cb)，主题为自定义 footer HTML 消毒渲染。与本轮开始的分支相比：共同祖先为 `c27abf36268001ebfcf4f478ba0f7bae1c19de22`，本分支独有 609 个提交，官方侧独有 26 个提交。该数字描述提交图，实际内容已有快照移植。

| 官方改动 | 当前源码核对 | 建议 |
| --- | --- | --- |
| `6e40d9a6` footer HTML 消毒 | 当前已有 `sanitizeFooterHtml` / DOMPurify，含外链 target/rel 处理 | 保留现实现并做 UI 回归，不能仅因 SHA 不在祖先中判定缺安全修复 |
| `5911c8cc` Redis 限流客户端取消记 499 | 当前已有 requestCanceledByClient 与 499 分支 | 无需重复移植 |
| `16369071` `/pg/` 路径归一 | 当前已有 NormalizeRelayPath 及选路调用 | 无需重复移植 |
| `b6977863` 首个非空流式内容计时 | 当前已有 WithFirstResponsePredicate、hasOpenAIStreamOutput 与回归 | 保留现实现 |
| `080997bf` Claude 流开始后不重试 | 当前已有流中失败、SkipRetry、协议错误和隐私保护定制 | 按行为回归，不覆盖整文件 |
| `5f56c685` Gemini 终态帧 | 当前已有集中处理 finish_reason | 按现有终态/失败测试验收 |
| `0d0d396f` 未完成任务利用 status 索引 | 本轮开始仍用 NOT IN/!=；本分支另排除 UNKNOWN 并处理 settlement_pending | 本轮已按本分支状态语义适配正向状态过滤，并覆盖 UNKNOWN/pending/历史 NULL 场景 |
| `5ff8157d` Claude 顶层组合 JSON Schema | 本轮已选择性移植，保留本分支工具调用及隐私合同，并减少普通 schema 重复解析 | schema/toolconv 15 个末级用例与受影响 Chat/Responses 入口 26 个末级用例通过，见 §8 上游记录 |
| `1c0b4d64` 订阅超额结算规则 | 本分支有钱包溢出、来源快照、速度异步和任务补差 | 不直接合入，按本分支订阅规则审查 |
| provider/plugin 新功能及模块拆分 | 改动范围较大，涉及自有 ChuanAPI、隐私和运行期模块 | 独立功能包再评估，不与这次计费切换捆绑 |

建议按行为选择少量性能/协议修复，不把“main 的 SHA 完全相同”作为本次交付目标。整包合并会同时触动计费、任务、插件、鉴权及自有 UI，扩大本次已经需要验收的变化范围。

## 8. 验证记录的使用

先前 `ops/qa/soleapi-speed-first/results/20261208` 下的结果属于其记录的源码和 4096 估价配置，保留为当次隔离 PG/Redis/mock 负载记录。2026-12-08 新增统一验收入口为 `ops/qa/speed-canvas-integration/`，各组记录自己的源码提交、工作区补丁/哈希与实际运行环境：

| 本轮验收 | 当前完成结果 | 证据 |
| --- | --- | --- |
| 128k、并发准入、会话/订阅、任务退款/恢复、批量结算与 schema | 22 个顶层测试、40 个末级用例通过，0 失败/跳过；PG 18.6/Redis 8.8.0 独立实例 | [速度回归报告](../qa/speed-canvas-integration/results/speed/RESULTS.md) |
| 输出冻结与上游上限 | 输出预算 131072、每 token 1 quota 时，4096/131072/32768 分别接受 32/1/4 个冻结；DTO 前后相等，上游 max 参数语义不变 | 同上及 `attempt-2` 原始 JSONL |
| Canvas/auth/路由与架构 | 42 个顶层测试、75 个末级用例通过，保留原失败尝试及修复后结果 | [后端汇总](../qa/speed-canvas-integration/results/backend/attempt-2/summary.json) |
| Claude schema/toolconv、受影响协议入口、Gemini 用量与终态 | 34 个顶层测试、111 个末级用例通过；relaykit 独立构建通过 | [上游协议报告](../qa/speed-canvas-integration/results/upstream/RESULTS.md) |
| 真实 Canvas 与主站授权、请求和逐 ID 账务 | 49 项通过，四笔请求的用户/Key/钱包/收据/消费日志一致，含失败与复用场景 | [Canvas 流程报告](../qa/speed-canvas-integration/results/local/20261208T030904Z-qlp4ghy9/canvas-flow-1796699630660327425/report.md) |
| 主站、Canvas、独立 setup 与浏览器页面 | 真实本地 PG/Redis/应用启动及浏览器分阶段记录 | [本地环境报告](../qa/speed-canvas-integration/results/local/RESULTS.md)、[浏览器记录](../qa/speed-canvas-integration/results/browser/RESULTS.md) |

新 schema 用例已证明只读事务检查及缺列拒绝，本地 supervisor 已记录真实迁移/恢复启动；完整分角色的新库/重复 migrate、独立 DML 账户 serve 与 fresh split 默认权限仍属于部署演练。新 128k 记录没有重跑生产负载，不能将旧 4096 样本写成新配置的吞吐或延迟结论。生产独立 CH 状态仍需读取实际环境配置与连接结果。
