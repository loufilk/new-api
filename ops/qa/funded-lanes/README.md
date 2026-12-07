# Funded lane 隔离验收

本目录把固定到达率、HTTP/SSE 传输、资金逐笔对账、PG/ClickHouse 投影和运行时观察分别验收。热账号走 `lane_paid_v1`，普通账号保留 `wallet` 路径。所有进程由同一个前台 `campaign.py` 启动并回收，适用于每次执行各自隔离 PID/网络的环境。

## 构建与运行

从仓库根目录构建候选、种子和分析组件。正式验收前应先保存完整代码，使四个 Go 二进制都包含同一个干净 Git SHA 的构建信息。

```bash
go build -o /absolute/output/gateway .
go build -tags funded_lane_qa -o /absolute/output/funded-seed ./ops/qa/funded-lanes
go build -o /absolute/output/projector ./cmd/billing-projection
go build -o /absolute/output/exporter ./cmd/billing-projection-exporter

python3 ops/qa/funded-lanes/make_campaign.py \
  --source-root /absolute/new-api \
  --candidate /absolute/output/gateway \
  --seed /absolute/output/funded-seed \
  --go /absolute/runtime/go/bin/go \
  --runtime-root /absolute/runtime \
  --projector /absolute/output/projector \
  --exporter /absolute/output/exporter \
  --clickhouse /absolute/runtime/clickhouse-common-static-26.11.12.3/usr/bin/clickhouse \
  --root /absolute/evidence/funded-steady \
  --output /absolute/evidence/funded-steady-config.json \
  --profile steady --headers-delay-seconds 2 \
  --limits ops/qa/funded-lanes/limits.delayed-headers.json --acceptance

python3 ops/qa/funded-lanes/campaign.py /absolute/evidence/funded-steady-config.json
python3 ops/qa/funded-lanes/check.py \
  --root /absolute/evidence/funded-steady \
  --profile steady --limits ops/qa/funded-lanes/limits.delayed-headers.json
```

`runtime-root` 提供只读 PostgreSQL 18.6、Redis 8.8.0 和 ClickHouse 26.11.12.3 可执行文件；运行数据全部位于新 evidence 目录。端口动态分配，拒绝旧工作区的 `55470` 与 `56561–56570`。首次创建默认且至少要求 3 GiB 空闲盘，运行期间保留至少 512 MiB；这两个预算可通过 `--min-start-free-mib` 与 `--min-free-mib` 提高，并写入本次配置及 fixture 的 `disk_budget`。PG 保留 fsync、full-page writes 和同步提交，`shared_buffers=128MB`、`max_connections=192`，WAL 上限为 1 GiB、下限 32 MiB。有效 PG 配置和资源观察随证据保存。

旧 `8e85a460` 持续负载使用 128 MiB WAL 上限，原日志出现 55 次 checkpoint 和 18 条过频警告，其失败结果保留在 `results/steady-8e85a460-20261207.json`。新默认显式增加 WAL 预算，三项持久性设置、共享缓冲、连接上限和性能验收门槛保持原值；不同配置的结果分别记录。

| Profile | 热账号 | 普通账号 | 到达窗口 | 长流 |
|---|---:|---:|---:|---:|
| `diagnostic` | 默认 3,000 RPM | 60 RPM | 默认 30 秒 | 默认 120 秒 |
| `steady` | 3,000 RPM | 60 RPM | 至少 1,800 秒 | 120 秒 |
| `step5000` | 5,000 RPM | 60 RPM | 至少 300 秒 | 120 秒 |
| `step10000` | 10,000 RPM | 60 RPM | 至少 300 秒 | 120 秒 |

热账号每 10 次请求中有 1 次 SSE。诊断可显式使用 `--rpm 30 --seconds 4 --stream-seconds 2` 快速检查接线；`diagnostic` 不会被 `check.py` 标为正式验收通过。阶梯和持续负载各使用新的 fixture，避免前一个运行的 owner、grant、usage 或投影改变核对范围。

正式三个 profile 固定使用两秒 headers 延迟和 64 个 grant。核对时同时比较 bootstrap 数量、原始 funding commands 和 PG 中 64 个 grant 的完整身份集合。

热账号请求 `max_tokens=16`，普通账号请求 `max_tokens=64`；mock 两者实际使用都固定为 128 输入、16 输出、14 quota。普通账号较大的显式输出上界使其预留覆盖实际使用，真实进入严格 paid-only 退款微批路径；每个请求保存原始输出上界。

mock 对实际收到的完整 request body 原始字节计算 SHA-256。资金核对把该摘要与同一个原始 owner 的 `lane_quote_v1.outbound_digest` 比较，同时逐 ID 核对客户端、mock 和 fixture 的输出上界，证明冻结报价对应实际发送内容。

`--headers-delay-seconds 2` 可模拟上游延迟两秒才返回 headers，用来检查等待上游时是否仍占有资金请求池连接。每个原 upstream ID 保存实际 `headers_ms`、`first_ms`、完整持续时间及固定延迟配置。报告同时保留客户端端到端 `first_ms` 和扣除同一 upstream 首内容时间的 `first_overhead_ms`；终态 overhead 同样按原 ID 减去完整 native 持续时间。SSE 时长从首内容发出后计满，headers 延迟不会缩短 120 秒流。带延迟的正式 profile 应在开跑前给端到端预算和 warmup 留出相应上游时间，gateway overhead 门限保持单独可见。

`limits.example.json` 是可修改的事前门限样例。生成配置时用 `--limits` 指定门限文件，默认使用该样例；配置固定其 SHA-256，启动前保存原始字节，核对时拒绝事后换门限。重点看三个独立 cohort 的 p95、普通账号、稳态完成率和积压斜率。所有请求最终成功，只能通过终态计数；它不能抵消到达窗口内的完成率不足、不断增长的排队或过大的 p95。

`limits.delayed-headers.json` 对应上述两秒 headers 延迟：端到端 p95 预算为热账号 3,000 ms、普通账号 2,500 ms；逐 ID gateway overhead 仍为热账号 1,000 ms、普通账号 500 ms。warmup 为 140 秒，覆盖两秒 headers 和完整 120 秒流。

## 真实 bootstrap 和资金入口

`bootstrap.py setup` 使用候选本身的 IM21 migrator，先以真实 `funded_bootstrap` login 建立应用 schema，再运行 `seed.go` 创建两个原始钱包/有限 Key、固定价格与自有 mock channel。随后导出充值前快照，转移对象所有权、退役该真实 migrator login，并执行新的 `lane-runtime-v1/00-install-writer-epoch.sql` 和 `01-install.sql`。

runtime 身份绑定实际 PG system ID、database OID、login/owner OID、generation、退役 login 和候选二进制 SHA-256。热账号显式 enroll；普通账号保持 ordinary admission policy。mock provider qualification 绑定本目录 `workload.py` 的 SHA-256、实际 origin、synthetic credential 摘要及固定输入/输出上界。

provider 的 `evidence_sha256`／`evidence_reference` 是运维提供的资格元数据。runtime 校验字段并将完整 profile 绑定进报价摘要，不会读取引用文档或自行证明真实供应商的计费上界。这里的固定 mock 上界由本目录代码和实际接收记录验证；真实供应商需要另外完成输入 framing、全部计费输出及附加费用规则的资格核验。

独立 seed 不执行资金 lane API。`bootstrap.py fund` 调用同一个候选的 `gateway funded-lane` operator CLI，并核验唯一的 `funded-lane-maintenance-v1`、`Committed: true` receipt。默认 64 个 grant、每个 1,000,000 quota、每个 pending 上限 64，账号 pending 配额之和为 4,096；所有 allocation 都有真实钱包/Key escrow 和 ledger receipt。每个 grant 的 owner 历史最多保留 4,096 条，64 个 grant 提供 262,144 条总容量，覆盖单次 90,000 个热请求的持续负载；已结算 owner 持续保留，验收不删除历史来腾出容量。负载停止且原始 owner/usage/统计队列排空后，同一候选的 `close` CLI 逐 grant 关闭和归还。

fund/close 总预算为 `grant 数 × 60 + 60` 秒，单次候选 CLI 仍有 60 秒进程上界；每个成功操作必须保留原始 committed receipt。资金、日志和投影排空默认 300 秒，可用 `--drain-timeout-seconds` 在开跑前指定 180–1,800 秒。`drain-observations.json` 保存实际队列数量、最近观测下降速率及据此计算的剩余时间；`next_retry_at=0` 的 parked 日志按实际 `last_error_code` 记录并直接报错。

ordinary 微批使用显式启动配置：最大 8 条、10 ms 收集窗口、2 个 worker、2,000 ms 事务期限。高频 lane 请求、lane 维护和 ordinary 请求使用可观察的独立 SQL pool。

## 独立分析消费者与故障恢复

传入 `--projector --exporter --clickhouse` 后，配置会加入独立 PG projection/exporter login、HTTPS ClickHouse、独立 CA/叶证书 pin，以及只 INSERT 的 CH writer 和只 SELECT 的 CH reader。启动时实际尝试 writer SELECT 和 reader INSERT，确认权限边界。最终同时导出 append-only raw、canonical 和 conflict 视图，按原 request ID 及完整 tuple 核对。

新生成配置显式以 `-mode worker -batch 128 -poll-interval 100ms` 启动 PG projector，减少非满批后的轮询等待。程序未传该参数时仍默认一秒；非法、溢出或非正 duration 在连接数据库前失败。原候选 `02fc8cb6` 的一秒轮询配置和增长门槛失败独立保留，不回写为新配置结果。

分析 namespace 使用 `fundedqa_<12 位 fixture ID>`，满足实际 exporter 的标识符约束。CH/exporter 故障后的未确认 claim 保留其自然 120 秒 lease 和 retry deadline；排空观察覆盖原始失败 cohort 的再次投递。

例如在持续负载第 600 秒，组合验证自有 ClickHouse 与 exporter 崩溃恢复：

```bash
python3 ops/qa/funded-lanes/make_campaign.py \
  --source-root /absolute/new-api --candidate /absolute/output/gateway \
  --seed /absolute/output/funded-seed --go /absolute/runtime/go/bin/go \
  --runtime-root /absolute/runtime --projector /absolute/output/projector \
  --exporter /absolute/output/exporter \
  --clickhouse /absolute/runtime/clickhouse-common-static-26.11.12.3/usr/bin/clickhouse \
  --root /absolute/evidence/funded-fault \
  --output /absolute/evidence/funded-fault-config.json \
  --profile steady --headers-delay-seconds 2 \
  --limits ops/qa/funded-lanes/limits.delayed-headers.json --acceptance \
  --fault-service clickhouse_exporter --fault-at-seconds 600 --fault-duration-seconds 10
```

fault controller 核验旧 PID/start ticks/executable，记录实际 SIGKILL 退出、连接拒绝、重启同一二进制及原 CH 数据保留。它还保存停机期间真实 `insert_unconfirmed` 的原 request ID，最终检查新 claim generation、自然 lease/retry deadline 和同一 payload 的成功 ACK。它不改 owner、金额、lease 或 retry 字段。

组合故障先 SIGKILL ClickHouse 并确认连接拒绝，通过同一个只读 PG snapshot 固定含 lane 请求的实际失败 cohort、原 payload、generation 和 lease；随后 SIGKILL exporter，第二次 snapshot 验证原 claim 仍未 ACK 且字段未变。CH 持续停止至少十秒，exporter 至少三秒；按原配置与数据重启 CH、等到 ready 后再重启同一 exporter 二进制。最终逐 ID 等待原 lease/retry 自然到期，验证更高 generation、原 source/hash 和成功 ACK，并独立完成全量 PG/CH 对账。

worker 在阶梯中的 SIGKILL/rejoin 单独记录实际进程重启与最终全量结果守恒；gateway 自身的维护线程也可合法消费待办任务，验收不把这部分归为重启 worker 的独占恢复。

也可指定 `gateway`、`worker`、`exporter`。gateway 中断后，没有终态使用证据的 `dispatched/unknown` owner 会保留 escrow。常规 `drain.py` 会因这些未决 owner 达到期限，不能把它当作“全部结清并关闭 grant”的成功路径。

网关强杀另用 `gateway_crash_runner.py`／`gateway_crash_check.py`：正常首次 `fund` 就提交 90 秒原始 lease，保存原命令和 `Committed` 回执；SIGKILL 后、重启前获取只读一致快照。后续按原 ID、完整 quote、实际 outbound body 摘要和客户端已收 upstream attempt 核对，等待真实 PG 时钟越过原 lease，要求原模糊请求继续保留 hold，重启后的完整 120 秒流仍能根据原证据结算。含未决 hold 的 grant 保留原状态，不进入常规 close；已结算请求仍须完成金额、统计和 PG/CH 对账。脚本、配置和候选 SHA 在运行前固定，结果作为独立故障诊断保存。

该诊断固定为 60 RPM、12 秒到达、零普通账号请求、两个 grant、两秒 headers；第 3 秒强杀 gateway，至少两秒后重启。配置放在运行目录同级，唯一 drain 指向本目录 checker 的 `drain --infra {ROOT}/fixture-infra.private.json --timeout-seconds 180`。runner 在运行前和清场后、checker 在离线核验时，都重新读取实际 Git、Go build、二进制和脚本指纹；因此全部验收期间保持本地候选源码不动，阶段报告可先单独保存到远端分支。

## 在途长流的实际优雅停机

在独立 `diagnostic` 中追加 `--graceful-termination --seconds 6 --stream-seconds 120`。控制器在六秒到达窗口结束一秒后，先读取同一个 mock 的实际活跃内容流，再向经 PID/start ticks/executable 核验的 gateway 发出 SIGTERM。worker 保持运行，gateway 的退出上界为 180 秒。

`graceful.json` 保存信号前实测状态、同一负载时钟、候选进程、SIGTERM 和退出时间。`check.py` 逐原 ID 核对信号前已有首内容、信号后完成、完整 120 秒 SSE、唯一 upstream attempt、终态 usage，以及同一 owner 的最终资金结算；提前退出、强杀、短流或未决 owner 均失败。该诊断可同时传入分析组件，沿用完整 PG/CH 核对。

## 核对与观察

`check.py` 在 `acceptance.json` 中分别保存以下结果：

- **固定到达/传输：** 每个计划序号、唯一 first attempt、实际发出时间、SSE 首内容、终止帧/usage/`[DONE]`、gateway ID、同一个 upstream attempt ID、实际 120 秒时长。
- **稳态性能：** 每 20 秒窗口、warmup 后的每个 cohort 完成率、端到端 p95、首内容及终态超过原 upstream 的逐请求耗时、native headers 等待、积压斜率、到达后排空数量。拒绝 generator 丢请求、超时追赶和重试降低分母。
- **逐笔资金：** 原 owner 的 user/Key/source/lane generation、原始 hold、terminal usage、settlement/cancellation event、grant 两侧守恒、allocation/return ledger、root wallet 和 Key remaining/used 守恒。
- **统计与 PG/CH：** lane applied/totals/pending、普通 log、generic outbox/applied/buckets/delivery、CH raw/canonical/conflicts；重复 raw 回放只能重复完全相同的 tuple。
- **后台稳态：** 每五秒保存 lane statistics、lane logs、PG projection、CH delivery 四条队列的真实数量和最老 pending 时间，另记 parked 日志和采样 SQL 整体耗时。warmup 后每个有效区间至少三个 20 秒窗口；每条队列的最老 pending 不超过 30 秒、深度不超过 `max(64, 计划总 RPS × 30)`、回归增长不超过每秒 0.1 条。最终排空不能抵消到达期间的持续增长。
- **真实调用观察：** funded 请求逐 ID 的 reserve/dispatch/observe/settle、实际完整写出围栏 `write_fence_ms`、上游 headers 等待 `headers_wait_ms`、根钱包/Key 写锁次数、结算队列等待；ordinary batch 的原 ID、实际 batch size、SQL/钱包/Key 锁计数和分摊；实际 SQL pool identity、连接等待和 in-use 峰值。
- **来源：** clean source SHA、Go build settings、实际运行二进制 hash、配置 hash、原生进程身份和故障时钟。短诊断、dirty tree 或缺一项证据均不能变成最终正式通过。

`export.py` 从实际拥有的 PG identity 中，以单个 repeatable-read/read-only snapshot 导出 raw rows。逐 ID JSONL 默认使用 gzip level 1；正式 profile 的 gateway/worker stdout 同样流式压缩，保存全部实际字节及每个进程的字节数、SHA-256；诊断可显式加 `--compress-logs`。常规 profile 在排空并关闭 grant 后，先停止应用/消费者、完成日志压缩，再导出一致快照；预期保留 unknown hold 的网关故障使用前述独立核验路径。PG 采样记录库大小、WAL 大小、磁盘余量、检查点与 IO；另记录自有进程及主机资源，无法读取的字段显式保存错误。失败 PG 采样及 deadlock 会阻止通过。所有 private config、凭据和 raw evidence 限定为当前 fixture 使用。

`pipeline-observation.json` 保留全部原始采样的汇总。仅受故障影响的后台队列排除事前固定区间 `[at, at + outage + 120 秒 lease + 60 秒 catchup]`：CH/exporter 组合影响 CH delivery，worker 影响 lane statistics/logs，其余队列继续完整核对。HTTP 到达、首次成功率和 p95 始终计算完整样本。持续负载在第 600 秒做 CH/exporter 故障，5,000 RPM 阶梯不注入故障，10,000 RPM 阶梯在第 30 秒停止 worker 10 秒，其受影响队列的稳定性区间从第 220 秒继续到第 300 秒。

## Harness 自测

```bash
python3 -m unittest discover -s ops/qa/funded-lanes -p 'test_*.py' -v
python3 ops/qa/funded-lanes/smoke.py \
  --root /absolute/evidence/funded-infra-smoke \
  --pg-bin-dir /absolute/runtime/pg18/usr/lib/postgresql/18/bin \
  --pg-lib-dir /absolute/runtime/pg18/usr/lib/x86_64-linux-gnu \
  --pg-share-dir /absolute/runtime/pg18/usr/share/postgresql/18 \
  --redis-bin /absolute/runtime/redis-8.8.0/src/redis-server
```

自测的变异案例覆盖丢到达、重试、短流伪装、全成功但积压增长、原 Key 交换、lane 静默回退、冻结 body 或输出上界改变、根锁证据缺失、归还 receipt 缺失、CH 复制 hash 后改 payload、仅普通钱包 outbox 冒充完整 lane 历史，以及优雅停机中的提前退出、强杀和未决原 ID。另用真实子进程核对日志压缩完整性和取消停机等待后仍可回收原进程。`smoke.py` 的结果固定声明 `gateway_qualified: false`，单独验证隔离基础设施与 mock 的真实 HTTP/SSE 协议。
