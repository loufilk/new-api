# SoleAPI 速度优先分支：实现与实测结果

日期：2026-12-08（Asia/Shanghai）。基线：`1332f2450b21f01a6db94a83e7d1e7bb05980778`。分支：`feat/soleapi-speed-first-20261208`。

**完整改造后，单个 combined 网关在本次隔离环境中连续 5 分钟承接热账户 10,000 RPM，同时运行普通账户 60 RPM 和每秒一次后台统计查询；50,300 次模型请求全部首次成功。** 热账户首字节 p99 为 30.60ms，逐请求扣除匹配模拟上游首包耗时后的 p99 为 9.07ms。两轮合计 60,360 笔请求完成逐 ID 对账，漏账、重复、错额及归属错误均为 0。

## 1. 代码状态与基线进度

完整功能首先提交为 `beb79cdf58643cc10e39cd206b13dceda0142005`，随后开始构建与测试。测试阶段补齐测试夹具依赖和三条新管理路由的 PAT scope；最终压测使用干净源码 **`917b93a4fc3c6946cb39dd6d24a80ee66143685d`**。之后的提交仅增加 QA 脚本、报告和已有测量证据。

| 旧建议 | 指定基线的实际进度 | 本分支的处理 |
| --- | --- | --- |
| 文档搜索、Key 诊断、图片像素预算、用户统计缓存 | 内容已进入基线 | 保留现有实现 |
| 输出费用预留 | 有 opt-in 试点；默认表达式预扣仍为 `C=0` | 轻量输入估算与预计输出费用用于快速冻结；实际费用仍按原计价逻辑结算 |
| 批量结算与恢复 | 已有恢复与退款微批；未覆盖全部普通结算 | 文本、音频、realtime、任务和 Midjourney 接入统一异步事件；任务补差与退款固定原身份 |
| 分片与角色隔离 | 已有 funded runtime v1、gateway/admin/worker 和独立池 | 速度模式直接避开逐请求 funded 资金状态机；保留历史账务与兼容恢复 |
| 日志异步与统计职责分离 | 普通日志仍同步写 `LOG_DB` | 展示日志独立批量队列；财务统计随结算事务写 PG 聚合桶 |
| 稳定低延迟 10k RPM | 基线没有通过证据 | 本报告提供固定到达率、普通账户并发、长流与逐请求证据 |

基线 funded 固定热请求仍有 40 条业务 SQL、5 次 BEGIN、5 次 COMMIT，另有 12 次普通配置版本读取；分片没有消除这部分请求内数据库往返。详见[基线核对报告](../../../../upgrade/soleapi-speed-first-baseline-audit.md)，其中对历史容量失败与本次结果作了分开标注。

## 2. 已实现的速度优先链路

正常转发路径使用短期余额视图和 Redis 在途冻结，请求结束后写结算事件，由 Worker 按用户批量落账。钱包、Key、逐请求凭证和 UTC 15 分钟统计桶在同一后台事务提交；展示日志独立批量写入。配置版本改为本地已应用快照，沿用通知和三秒巡检，个人费率等使用一秒缓存。

| 行为 | 本分支默认设置 |
| --- | --- |
| 计费入口 | `BILLING_MODE=speed_first` |
| 余额缓存 | 5 秒 |
| 输出费用估计 | 至多 4096 个预计输出 token；不修改实际发送上游的输出上限 |
| 冻结 | Redis Lua；异常冻结 TTL 30 分钟 |
| 批结算 | 4 workers、最多 256 事件、100ms 间隔 |
| 入队 | Redis Stream，近似上限 100,000 条 |
| 展示日志 | 32,768 条 / 64MiB 有界队列，512 条 / 100ms 批写 |
| 统计 | 永久用户总桶和事件凭证，维度明细桶保留 24 个 UTC 月 |

资金约束按速度目标放宽：余额视图可能滞后；Redis 冻结失败时按正余额缓存放行；实际扣账允许负付费余额；Stream 裁剪和 Redis AOF 故障窗口允许产生待后续改善的误差。XADD 失败会尝试一次有界 PG 直接结算，两者均失败记录 `lost`。展示日志满队列或写入失败会丢弃并计数。相同事件的后台去重、原用户/Key 归属及 API Key 认证继续保留。

运行配置、恢复与分角色示例见[实现说明](../../../../upgrade/soleapi-speed-first.md)和[Compose 配置](../../../../upgrade/soleapi-speed-first.compose.yml)。切换为 `strict` 只改变新请求入口，兼容版本继续处理旧速度队列和 v3 任务。

## 3. 被测环境与负载

| 项目 | 实测配置 |
| --- | --- |
| 应用源码 | `917b93a4fc3c6946cb39dd6d24a80ee66143685d`，`vcs.modified=false` |
| 构建 | Go 1.27.4，Linux amd64，`api_only`，版本 `speed-first+g917b93a4fc3c` |
| 应用二进制 SHA256 | `e4a1c6e786cebfa43f046b55df8d1d3362a8a01d7d21e7b6e0f9e64fa01ff5c2` |
| 进程 | 单 combined 网关，`GOMAXPROCS=4` |
| PostgreSQL | 18.6，`fsync=on`、`synchronous_commit=on`、`full_page_writes=on` |
| Redis | 8.8.0，AOF everysec |
| 主库池 | 最大 50、空闲 20 |
| 日志池 | 同一隔离 PG 的独立池，最大 8、空闲 4 |
| 文件描述符 | soft/hard 均为 16,384 |
| 上游 | loopback 模拟服务，首包目标延时 20ms；固定输入 128、输出 16 token |
| 到达与重试 | 热账户固定 10,000 RPM，普通账户固定 60 RPM；独立到达时钟，不重试 |

60 秒阶段含 10% 两秒流；300 秒阶段含 10% 120 秒流，并发执行每秒一次普通用户 `/api/log/self/stat` 查询。长流停止新增到达后继续正常运行约 120 秒，直到全部请求完成。两个阶段使用同一应用和数据库实例。

本次结果覆盖上述后端模型和合成计价合同，持续到达时长为 5 分钟。普通账户的随载延迟直接列在下表；没有单独的普通账户空载测量，不能据此计算其相对空载的延迟增幅。

构建与依赖证据：[build-provenance.json](build-provenance.json)、[gateway-build-info.txt](gateway-build-info.txt)、[seed-build-info.txt](seed-build-info.txt)、[dependencies/versions.txt](dependencies/versions.txt)、[fd-limits.txt](fd-limits.txt)。

## 4. 吞吐、首字节延迟与排空

分位数采用 nearest-rank，单位毫秒。首字节耗时来自客户端；“扣除上游后”是按 `upstream_attempt_id` 匹配、确认 fixture ID 后逐请求相减，包含本机传输和调度开销。

| 指标 | 60 秒阶段 | 300 秒长流阶段 |
| --- | ---: | ---: |
| 热账户首次成功 | 10,000 / 10,000 | 50,000 / 50,000 |
| 普通账户首次成功 | 60 / 60 | 300 / 300 |
| 重试 / 拒绝 / 漏发 | 0 / 0 / 0 | 0 / 0 / 0 |
| 热账户首字节 p95 / p99 | 23.43 / 25.79 | 24.48 / 30.60 |
| 热账户扣除上游后 p95 / p99 | 2.68 / 4.88 | 3.66 / 9.07 |
| 普通账户首字节 p95 / p99 | 24.17 / 35.27 | 27.33 / 56.29 |
| 普通账户扣除上游后 p95 / p99 | 3.65 / 14.41 | 6.59 / 35.57 |
| 客户端峰值并发 | 45 | 2,032 |
| 模拟上游峰值并发 | 42 | 2,025 |
| 后台统计查询 | 未加入 | 300 / 300 成功 |
| 后台统计 p95 / p99 | — | 11.86 / 18.31 |

长流阶段每个计划分钟包含 10,000 次热账户到达、60 次普通账户到达，最终均成功。逐分钟分布见 [latency-per-minute.csv](latency-per-minute.csv)，普通用户统计的完整汇总见 [background-stat-summary.json](background-stat-summary.json)。

两阶段累计完成 5,176 个资金批次、60,360 个事件和 60,360 条展示日志。主库及日志池累计等待次数、等待时间均为 0；direct fallback、结算失败、lost、死信、重复事件和展示日志丢弃均为 0。最终直接查询 Redis 得到 `XLEN=0`、`XPENDING=0`、DLQ 长度 0。网关、PG 与 Redis 正常关闭，Redis 完成最终 AOF fsync。

`status-after300.json` 的五秒采样指标仍显示 pending/stream_length 为 2，入队与已应用均为 60,360；该采样不能单独作为最终排空依据。最终排空取自随后直接读取的 Redis 结果，原快照按实保留。归档后的参数化脚本已加强等待和失败退出条件，未改写此次历史状态。

证据：[status-after300.json](status-after300.json)、[stream-length.json](stream-length.json)、[stream-pending.json](stream-pending.json)、[dead-letter-length.json](dead-letter-length.json)、[shutdown.json](shutdown.json)。

## 5. 60,360 笔独立对账

核对器从公开合成合同独立计算每次费用：`(128 + 16 × 4) × 0.075 × 1 = 14.4`，按正数 half-up 取整为 **14 quota**。以客户端 request ID 关联 PG receipt，检查用户、Key、资金来源与金额，再比较钱包、Key、用户请求数和总统计桶。

| 对象 | 请求数 | 应扣 / 实扣 quota |
| --- | ---: | ---: |
| 热账户 | 60,000 | 840,000 / 840,000 |
| 普通账户 | 360 | 5,040 / 5,040 |
| 合计 | 60,360 | 845,040 / 845,040 |

缺失凭证、多余凭证、重复 request ID、重复 event ID、空 ID、错用户、错 Key、错额和错资金来源均为 **0**。`after60 − before`、`after300 − before`、`after300 − after60` 三组金额与计数核对全部一致。旧 `quota_data` 未重复记录新速度消费。

原始客户端、模拟上游、后台查询和逐笔 receipt 均已压缩保留；文件 hash 见 [evidence-manifest.json](evidence-manifest.json)。核对报告为 [reconciliation-phase60.json](reconciliation-phase60.json) 和 [reconciliation.json](reconciliation.json)，逐笔凭证为 [after300.receipts.csv.gz](after300.receipts.csv.gz)。

## 6. 功能测试与已知基线问题

本次新增功能的定向测试最终为 **24 PASS、0 FAIL、0 SKIP**：model 19 项、service 3 项、relay/helper 1 项、进程角色 1 项。覆盖批次与重放、事务回滚、原资金退款、订阅周期、负余额充值和 strict 切换、Redis 冻结/故障放行/pending 恢复、日志丢弃、统计边界、缓存隔离、任务补差、输出预算不变和 worker 所有权。

测试在完整功能提交后分批执行。初始编译被终止后使用串行低内存编译；服务测试夹具补齐网络会话和清理所需的表依赖后，受影响的 session 用例单独复跑通过。原服务失败记录与最终成功记录均保留，详见 [focused-tests-summary.json](focused-tests-summary.json)、[model-tests-summary.json](model-tests-summary.json) 及相应 JSON gzip。

另外运行的 `TestAccessTokenRouteRulesCoverEveryDashboardRoute` **仍失败**，原因是指定基线已经存在以下四项缺失的显式 scope 声明：

- `GET /api/option/public-model-lines`
- `PUT /api/option/public-model-lines`
- `GET /api/user/topup/history`
- `GET /api/user/public-model-line`

本分支新增的三条 speed 管理路由已显式声明 `billing:read` / `billing:write`，其断言通过，压测也使用 scoped 管理 PAT 成功读取状态。上面四项的原路由与权限行为保留；该仓库级覆盖测试的失败没有被记为通过。证据：[baseline-scope-gaps.json](baseline-scope-gaps.json)、[routes-tests.json.gz](routes-tests.json.gz)。

## 7. 复现和复核入口

完整构建与两阶段测量命令见 [QA README](../../README.md)。原始性能负载器来自被测提交中的 `ops/qa/core-upgrade/harness.py`，本目录新增脚本封装依赖生命周期、参数和结果校验。参数化版本在实测后仅做静态语法检查；归档核对器直接读取已保留数据重新计算结果，不发请求。

从仓库根目录执行下列命令可在副本上复核两轮记录：

```bash
qa_review=$(mktemp -d)
cp -R ops/qa/soleapi-speed-first/results/20261208/. "$qa_review/"
python3 ops/qa/soleapi-speed-first/reconcile.py --directory "$qa_review" --stage phase60
python3 ops/qa/soleapi-speed-first/reconcile.py --directory "$qa_review" --stage final
```

脚本支持原始 JSONL 和归档 gzip；输入 hash 按原始内容计算。报告包含自身脚本 SHA256，所有文件的归档 hash 集中记录在 manifest。此交付为已推送的开发分支，生产配置和运行实例未改动。
