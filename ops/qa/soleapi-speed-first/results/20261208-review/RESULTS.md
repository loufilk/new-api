# 128k 估价、前后端复核与升级验收

日期：2026-12-08（Asia/Shanghai）。分支：`feat/soleapi-speed-first-20261208`。用户指定基线：`1332f2450b21f01a6db94a83e7d1e7bb05980778`。

默认输出估价已从 4096 改为 **131072（128k）**，只影响请求资金估价，保留发送上游的实际输出上限。本轮在完成代码后进行后端回归、前端生产构建、真实浏览器检查、旧库升级和两组 10,000 RPM 对照；发现的问题已修复后复核相应行为。

同一完整应用二进制、相同 PG/Redis 持久性和连接预算下，两组各 60 秒对照均完成 10,000 个热账户请求、60 个普通账户请求和 60 次后台统计查询。20,120 个模型请求全部首次成功；逐 ID 收据、展示日志及钱包、Key、统计桶对账一致。128k 组热账户首字节 p95/p99 为 **25.81/34.86ms**，4096 组为 **25.90/40.28ms**。

## 1. 交付与实测源码

| 检查点 | 用途 |
| --- | --- |
| `7cc907bf4f2be4cbc0b2436584e5fed26ea4bc38` | 本轮主要修复、128k 估价、启动分离及新运维面板；与首轮本地测试提交的源码 tree 相同 |
| `af4b38b3440bd5e4be12765bbc4718e8dfb0efc8` | 补齐 realtime 测试 fixture 的 ChannelMeta；补充模型能力上限的设计差距 |
| `0ca4c2353ac584d2233aa3a6580dbf9881f4564d` | 最终面板断点优化；本次旧库升级和两组 A/B 使用此干净源码构建的完整二进制 |
| `3d7c62681986a48bf3823f5859778514686090c0` | 最终产品源码；校准额度设置页与 7 个语言的说明，保留任务计费差异，修正 QA 端口预检 |

最终产品与 A/B 被测版本之间 **Go 源码、Go 模块及依赖文件没有变化**。最终文案版本重新执行受影响设置页的 11 项回归和生产构建，并重新构建完整应用、通过实际 HTTP 校验嵌入资源。后续证据归档提交不再改变产品代码。

| 完整应用 | SHA256 |
| --- | --- |
| 升级与 A/B 被测应用（0ca4c235） | `e26242093535f2536c81bf6d6bc104fba330a37fcf68aa471d785a27ad9330d9` |
| 最终含 UI 应用（3d7c6268） | `83a2339979f597078d920fc6a260dde8c3dd6058286c7a5939bf97295d0c45b6` |

两次均为 Go 1.27.4、Linux amd64、`buildvcs=true`、`vcs.modified=false`，包含生产前端。构建信息见 [build-tested/binaries.json](build-tested/binaries.json) 与 [build-final/binary-provenance.json](build-final/binary-provenance.json)。

## 2. 128k 如何工作

`common/speed_billing.go` 默认 `OutputEstimateTokens=128*1024`，环境变量为：

```dotenv
SPEED_BILLING_OUTPUT_ESTIMATE_TOKENS=131072
```

`relay/helper/speed_billing.go` 为 OpenAI Chat、Responses、Claude、Gemini 读取请求输出上限，取请求上限与估价配置的较小值。未提供上限时采用配置值；已有明确较低上限的请求保留较低估价。helper 只读取 DTO，回归比较了估价前后的请求 JSON。OpenAI 的显式零与兼容提供方的 `GetMaxTokens` 回退规则保持一致。

输出估价是交给既有计价公式的一个数，不会生成、分词或遍历 131072 个输出 token，也没有增加数据库或 Redis 往返。主要影响是资金准入：相同输出单价下，默认上限对应的输出预留部分为原来的 32 倍。输入和其他计费项另外参与，所以整笔预留并非一律增加 32 倍。低余额、多 Key 并发和长流账户更容易因在途估价不足而被拒绝。

当前仍未把模型目录 `MaxOutputTokens` 接入估价。这项后续改进应读取已有内存快照，让小输出模型少冻结资金，保持逐请求无新增 SQL。实际用量、实际售价与上游输出参数继续沿用现有语义。

## 3. 4096 / 131072 对照

### 环境与负载

| 项目 | 两组共同配置 |
| --- | --- |
| 应用 | 同一 0ca4c235 完整二进制，combined，GOMAXPROCS=4 |
| PostgreSQL | 18.6；fsync、synchronous_commit、full_page_writes 均 on |
| Redis | 8.8.0；AOF everysec |
| 连接预算 | 主库最大 50，独立日志连接池最大 8；日志库为同一隔离 PostgreSQL |
| 到达率 | 热账户 10,000 RPM，普通账户 60 RPM，固定到达时钟，无重试 |
| 每组时长 | 60 秒新增到达；10% 为 2 秒流式请求；完成后正常排空 |
| 后台查询 | 普通账户每秒一次统计，共 60 次 |
| 模拟上游 | loopback，目标首包约 20ms；实际用量固定输入 128、输出 16 token |
| 请求输出参数 | 两组均实际发送 `max_tokens=131072` |
| 唯一实验配置差异 | 输出估价分别为 4096、131072；各自使用新建隔离数据集 |

分位数采用 nearest-rank。配对差值是逐请求客户端首字节耗时减模拟上游首字节耗时，仍包含本机传输和调度。

| 指标 | 4096 | 131072 |
| --- | ---: | ---: |
| 热账户首次成功 | 10,000 / 10,000 | 10,000 / 10,000 |
| 普通账户首次成功 | 60 / 60 | 60 / 60 |
| 重试 / 拒绝 / 漏发 | 0 / 0 / 0 | 0 / 0 / 0 |
| 热账户首字节 p95 / p99 | 25.90 / 40.28ms | 25.81 / 34.86ms |
| 热账户配对差值 p95 / p99 | 5.08 / 18.92ms | 4.88 / 11.52ms |
| 普通账户首字节 p95 / p99 | 31.65 / 43.18ms | 27.26 / 36.01ms |
| 普通账户配对差值 p95 / p99 | 10.91 / 22.26ms | 6.48 / 15.26ms |
| 统计查询成功 | 60 / 60 | 60 / 60 |
| 统计查询 p95 / p99 | 19.07 / 40.75ms | 19.39 / 46.22ms |
| 客户端排空时间 | 1.97s | 1.96s |
| 最终 Stream / PEL / DLQ | 0 / 0 / 0 | 0 / 0 / 0 |

本次对照未观察到 128k 估价导致转发延迟上升或新增拒绝。每组是一次顺序执行的 60 秒样本，不能把尾延迟较低归因为 128k 带来的加速。普通账户每组 60 个样本，表内是随载表现；本轮没有普通账户空载对照。

先前 `../20261208/` 的 5 分钟长流证据属于其记录的旧源码与配置，继续原样保留，不合并成当前版本的 30 分钟持续稳定结论。

### 逐请求核对

两组上游接收的 20,120 次 `max_tokens` 全部为 131072，确认调节估价未改变转发参数。每组客户端请求、fixture 与上游 attempt 均唯一，首字节样本全量成功配对。

合成计价合同：`(128 + 16 × 4) × 0.075 × 1 = 14.4`，按正数 half-away-from-zero 记为每次 **14 quota**。每组收据 10,060 行、展示日志 10,060 行；每笔用户、Key、金额与资金来源一致。热账户钱包、Key、总统计桶变化 140,000 quota，普通账户变化 840 quota，合计 140,840 quota。两组共 281,680 quota。

缺失、多余、重复 ID 与错额均为零；旧 `quota_data` 请求数、金额增量为零，没有重复统计。核对对象是钱包、Key、持久收据、统计桶与展示日志；本 harness 没有导出逐行 `BalanceLedger`。

完整结果：[估价对照汇总](integration/estimate-comparison.json)、[4096 对账](estimate-4096/reconciliation.json)、[131072 对账](estimate-131072/reconciliation.json)。各组目录保留 client/mock/stat 原始 gzip、逐笔收据和日志 CSV、前后 SQL 快照、状态、排空与关闭记录。

## 4. 旧库升级与运行账户验证

先用指定 `1332f245` 的二进制创建旧库，再注入合成账户、Key、非零余额/用量与显式价格选项。旧库没有速度表。使用候选完整应用迁移两次，然后使用无 DDL 权限的运行账户启动三个角色。

| 项目 | 实测结果 |
| --- | --- |
| 第一次迁移 | 成功，旧余额、用量、请求数、Key 摘要/状态与价格选项保持不变 |
| 第二次迁移 | 成功，列、索引、约束与第一次迁移后相同 |
| gateway / admin / worker | 都在约 0.30 秒得到 readiness 200，随后正常 exit 0 |
| 运行账户权限 | 无 superuser、CREATE ROLE/DATABASE/SCHEMA、TEMP 或关系所有权；具备必要 DML |
| 运行阶段 DDL | 0 条；schema 在三角色启动前后相同 |
| 权限初始化 | 9 条策略，2 个内置角色 |
| 缺必需 payload 列 | 应用自行 exit 1，明确提示先迁移，从未 ready |
| 嵌入前端 | 完整二进制返回首页 HTTP 200 与 JS 资源引用 |

原始 schema、SQL 快照和日志见 [upgrade/validation.json](upgrade/validation.json) 及同目录。大 schema 文件以 gzip 保留。最终 3d7c6268 二进制另短启新隔离环境，实际 HTTP 返回的 6 项 JS/CSS 均与最终 dist 逐字节一致，并包含新的预留倍率文案；结果见 [smoke-final/validation.json](smoke-final/validation.json)。

生产切换顺序为停止旧入口新增请求、排空、用迁移账户运行一次 migrate、赋予新表必要 DML、启动 worker，再启 gateway/admin。已启用 funded runtime 的库先由原兼容 owner 处理在途和未知请求、返还剩余预算；速度迁移不会自动接管或清空旧资金权利。

关闭速度模式应使用本分支兼容镜像切换新入口为 strict，保留速度队列、表与 v3 任务恢复。已有同账户请求不应随机落在旧严格入口与新速度入口。完整步骤与 Compose 见[升级设计报告](../../../../upgrade/soleapi-speed-review-20261208.md)及[角色配置](../../../../upgrade/soleapi-speed-first.compose.yml)。本轮操作均在隔离数据集，生产实例未改动。

## 5. 本轮发现并修复的问题

| 范围 | 修复与结果 |
| --- | --- |
| 订阅 | 首份不足时继续选择后续足额订阅；按已有政策处理禁止钱包溢出，冻结已选资金归属 |
| 异常上游用量 | 超大 token 统计饱和处理，保留有效费用事件 |
| 异步任务 | 终态金额先在任务行固定，再发布稳定补差事件；崩溃后按同一决定恢复 |
| Midjourney | 退款必须由已持久化 FAILURE 终态触发，避免成功/失败竞态先退款 |
| Realtime | 预留失败重试不重复累计已观察用量 |
| 赠金 | 过期或撤销来源不被 legacy 回退查询重新启用 |
| 死信 | 旧记录读取再次脱敏；重放保持原事件 ID 与账户 |
| 启动与升级 | migrate/serve 分离、运行节点无 DDL、缺列检查、默认权限初始化、profile/CLI 语义修正 |
| 管理路由 | 补齐 4 个既有路由的显式 PAT scope，整体路由声明覆盖用例通过 |
| 任务查询 | 选择性适配官方正向状态过滤，保留 UNKNOWN、pending、历史 NULL 和在途 100% 的语义 |
| 前端 | 负余额显示与余额购买判断、查询按用户隔离、身份切换清理、故障/未知状态与死信确认 |
| 设置说明 | 去掉旧的“不估输出”说法，信任阈值注明 strict，预留倍率按表达式/旧倍率的实际作用说明 |

后端审查细节见[修复记录](../../../soleapi-speed-backend-review-20261208.md)。新面板复用共享 Card、StatCard、StaticDataTable、ConfirmDialog 和 CopyButton；没有以 UI 检查替代后台鉴权。

## 6. 前后端验证与 UI

| 检查 | 结果 |
| --- | --- |
| 后端聚焦回归 | 37 个顶层用例，含子用例 86 项 PASS；0 SKIP |
| 前端相关回归 | 4 文件 28 项 PASS；断点优化后面板 10 项复跑 PASS |
| 最终额度设置页回归 | 11 项 PASS，覆盖现有数值输入、保存与校验 |
| 最终前端生产构建 | PASS，11.14 秒 |
| 完整类型检查 | 最终 3d7c6268 完整检查 PASS；TypeScript 7.0.2，单线程/单 builder，76.45 秒（120 秒上限） |
| Chromium | 156.0.8078.79，15 项页面/交互检查 PASS，0 未处理 JS 异常 |
| 最终完整 Go 构建 | PASS；后续真实 HTTP 嵌入资源检查 PASS |

浏览器运行真实 production dist，API/session 为隔离合成 fixture，时区 Asia/Shanghai。后台管理员/PAT scope 校验另由真实 PG/Redis 路由用例验证。截图中的 ClickHouse 是合成配置示例，本轮数据库实际验证为 PG18.6/Redis8.8，没有真实 CH 实例写入测试。

界面检查覆盖手动/自动刷新、页面重载、取消重放不发 POST、确认仅发送一次请求、pending 禁用、Redis 不可用、状态报错、空死信与普通用户 403。1440px 改为两列指标，1920px 四列，390/320px 单列；整页无横向溢出，宽表只在自身区域横向滚动。

新页面入口：**系统设置 → 计费与支付 → 速度计费状态**，路径 `/system-settings/billing/speed`。控制台入口为超级管理员；后台 API 要求管理员身份，PAT 读取/重放分别要求 `billing:read`/`billing:write`。

页面显示共享 Redis 队列、待确认与死信，本节点结算/展示日志计数，当前估价配置、主库/日志库类型和连接池。进程计数明确标为本节点，队列不可采样显示未知，不伪装成零积压。

截图：[桌面概览](ui/desktop-overview-zh.png)、[配置与死信](ui/desktop-configuration-deadletters-zh.png)、[手机概览](ui/mobile-overview-zh.png)、[320px](ui/small-mobile-overview-zh.png)、[重放确认](ui/mobile-replay-confirmation-zh.png)。

## 7. SoleAPI、旧分片、CH 与官方版本

已采用短余额视图、Redis 在途冻结、后台按用户微批扣款、实际消费允许负余额、稳定事件与 PG 收据去重、PEL 恢复、PG 15 分钟统计桶和独立展示日志队列。

仍需继续演进的部分：模型能力上限参与估价；总桶/明细分表和明细月分区；CH 时延分位、多维分析与受控历史重建；跨节点运行指标、队列年龄与告警；长期收据/账本增长治理。Sole 视频任务提交只冻结、完成首次扣款；本分支保留 NewAPI 提交估值扣款、终态补差，这是明确的业务合同差异。

旧分片保留历史 grant/return/usage、原 Key/价格/来源、幂等恢复、角色隔离、连接预算和排空。新 speed 请求不再走 PG funded lane 的逐请求 Reserve/Prepare/Send/Observe/Settle 权限链。

CH 已有独立 `LOG_SQL_DSN`、驱动/DDL/TTL、连接池和 speed 日志异步批写。未设置独立日志连接时仍使用主库；Compose 不会自动创建 CH 或 Grafana。新页面是计费运维面板，Sole 的 CH perf/analyze/pivot 专用分析页仍属后续工作。

2026-12-08 核实官方 main 为 [`6e40d9a639ff048ac4e0ac6634b724a8c16215cb`](https://github.com/QuantumNous/new-api/commit/6e40d9a639ff048ac4e0ac6634b724a8c16215cb)。当前已等价实现多项安全/流式修复，本轮按本分支任务状态适配官方 `0d0d396f` 查询优化；Claude 组合 JSON Schema 等协议变化适合单独移植。按行为选择修复，避免整包覆盖本分支订阅、任务和资金来源合同。详细逐项对照见[设计与官方核对报告](../../../../upgrade/soleapi-speed-review-20261208.md)。

## 8. 首次失败及证据复核

保留了三类真实执行记录：初始 realtime fixture 缺少 ChannelMeta，修正测试 fixture 后相应用例通过；类型检查的 SIGKILL 与最终检查状态分别记录；升级通过后的下一套 QA fixture 因 TIME_WAIT 预检失败，当时尚未发负载。QA 端口检查改用 SO_REUSEADDR，并确认仍会拒绝活跃监听端口；随后仅分别执行两组估价，没有重跑已经通过的升级。

旧失败记录没有覆盖为成功。后端汇总见 [backend/summary.json](backend/summary.json)，前端命令与结果见 [frontend/README.md](frontend/README.md)，升级/压测执行汇总见 [integration/combined-summary.json](integration/combined-summary.json)。所有 PG/Redis 与应用测试进程均已清理；缺列用例的自主 exit 1 是预期结果。

复核已归档的逐请求数据无需启动服务。先复制证据到临时目录，再运行：

```bash
qa_repo=$(git rev-parse --show-toplevel)
qa_evidence=$(mktemp -d)
cp -R ops/qa/soleapi-speed-first/results/20261208-review/. "$qa_evidence/"
python3 "$qa_evidence/scripts/reconcile-estimates.py" --repo "$qa_repo" --directory "$qa_evidence/estimate-4096" --estimate 4096
python3 "$qa_evidence/scripts/reconcile-estimates.py" --repo "$qa_repo" --directory "$qa_evidence/estimate-131072" --estimate 131072
```

`scripts/` 保存本轮构建、supervisor、首次失败版本与对账脚本。新环境运行时准备干净候选 checkout、1332f245 baseline worktree、Go1.27.4、已构建 web/dist、PG18.6/Redis8.8.0；`build.sh` 参数依次为候选目录、旧基线目录、Go 程序、构建输出目录。`integration.py --help` 列出各二进制和依赖路径及 `--section`，每个 section 应在同一执行环境内拥有并清理自己的 loopback 进程。

原始记录、截图和脚本的逐文件 SHA256 见 `evidence-manifest.json`。数据库目录、二进制和可用测试凭据不纳入归档；脚本运行时重新产生隔离凭据。
