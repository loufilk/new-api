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
  --profile steady --acceptance

python3 ops/qa/funded-lanes/campaign.py /absolute/evidence/funded-steady-config.json
python3 ops/qa/funded-lanes/check.py \
  --root /absolute/evidence/funded-steady \
  --profile steady --limits ops/qa/funded-lanes/limits.example.json
```

`runtime-root` 提供只读 PostgreSQL 18.6、Redis 8.8.0 和 ClickHouse 26.11.12.3 可执行文件；运行数据全部位于新 evidence 目录。端口动态分配，拒绝旧工作区的 `55470` 与 `56561–56570`。首次创建默认要求至少 1.5 GiB 空闲盘，运行期间保留至少 512 MiB；这两个预算可通过 `--min-start-free-mib` 与 `--min-free-mib` 提高，并写入本次配置。PG 保留 fsync、full-page writes 和同步提交，WAL 上限设为 128 MiB。

| Profile | 热账号 | 普通账号 | 到达窗口 | 长流 |
|---|---:|---:|---:|---:|
| `diagnostic` | 默认 3,000 RPM | 60 RPM | 默认 30 秒 | 默认 120 秒 |
| `steady` | 3,000 RPM | 60 RPM | 至少 1,800 秒 | 120 秒 |
| `step5000` | 5,000 RPM | 60 RPM | 至少 300 秒 | 120 秒 |
| `step10000` | 10,000 RPM | 60 RPM | 至少 300 秒 | 120 秒 |

热账号每 10 次请求中有 1 次 SSE。诊断可显式使用 `--rpm 30 --seconds 4 --stream-seconds 2` 快速检查接线；`diagnostic` 不会被 `check.py` 标为正式验收通过。阶梯和持续负载各使用新的 fixture，避免前一个运行的 owner、grant、usage 或投影改变核对范围。

热账号请求 `max_tokens=16`，普通账号请求 `max_tokens=64`；mock 两者实际使用都固定为 128 输入、16 输出、14 quota。普通账号较大的显式输出上界使其预留覆盖实际使用，真实进入严格 paid-only 退款微批路径；每个请求保存原始输出上界。

`--headers-delay-seconds 2` 可模拟上游延迟两秒才返回 headers，用来检查等待上游时是否仍占有资金请求池连接。每个原 upstream ID 保存实际 `headers_ms`、`first_ms`、完整持续时间及固定延迟配置。报告同时保留客户端端到端 `first_ms` 和扣除同一 upstream 首内容时间的 `first_overhead_ms`；终态 overhead 同样按原 ID 减去完整 native 持续时间。SSE 时长从首内容发出后计满，headers 延迟不会缩短 120 秒流。带延迟的正式 profile 应在开跑前给端到端预算和 warmup 留出相应上游时间，gateway overhead 门限保持单独可见。

`limits.example.json` 是可修改的事前门限样例。生成配置时用 `--limits` 指定门限文件，默认使用该样例；配置固定其 SHA-256，启动前保存原始字节，核对时拒绝事后换门限。重点看三个独立 cohort 的 p95、普通账号、稳态完成率和积压斜率。所有请求最终成功，只能通过终态计数；它不能抵消到达窗口内的完成率不足、不断增长的排队或过大的 p95。

## 真实 bootstrap 和资金入口

`bootstrap.py setup` 使用候选本身的 IM21 migrator，先以真实 `funded_bootstrap` login 建立应用 schema，再运行 `seed.go` 创建两个原始钱包/有限 Key、固定价格与自有 mock channel。随后导出充值前快照，转移对象所有权、退役该真实 migrator login，并执行新的 `lane-runtime-v1/00-install-writer-epoch.sql` 和 `01-install.sql`。

runtime 身份绑定实际 PG system ID、database OID、login/owner OID、generation、退役 login 和候选二进制 SHA-256。热账号显式 enroll；普通账号保持 ordinary admission policy。mock provider qualification 绑定本目录 `workload.py` 的 SHA-256、实际 origin、synthetic credential 摘要及固定输入/输出上界。

独立 seed 不执行资金 lane API。`bootstrap.py fund` 调用同一个候选的 `gateway funded-lane` operator CLI，并核验唯一的 `funded-lane-maintenance-v1`、`Committed: true` receipt。默认 64 个 grant、每个 1,000,000 quota、每个 pending 上限 64，账号 pending 配额之和为 4,096；所有 allocation 都有真实钱包/Key escrow 和 ledger receipt。每个 grant 的 owner 历史最多保留 4,096 条，64 个 grant 提供 262,144 条总容量，覆盖单次 90,000 个热请求的持续负载；已结算 owner 持续保留，验收不删除历史来腾出容量。负载停止且原始 owner/usage/统计队列排空后，同一候选的 `close` CLI 逐 grant 关闭和归还。

ordinary 微批使用显式启动配置：最大 8 条、10 ms 收集窗口、2 个 worker、2,000 ms 事务期限。高频 lane 请求、lane 维护和 ordinary 请求使用可观察的独立 SQL pool。

## 独立分析消费者与故障恢复

传入 `--projector --exporter --clickhouse` 后，配置会加入独立 PG projection/exporter login、HTTPS ClickHouse、独立 CA/叶证书 pin，以及只 INSERT 的 CH writer 和只 SELECT 的 CH reader。启动时实际尝试 writer SELECT 和 reader INSERT，确认权限边界。最终同时导出 append-only raw、canonical 和 conflict 视图，按原 request ID 及完整 tuple 核对。

例如在持续负载第 600 秒，停止自有 ClickHouse 10 秒：

```bash
python3 ops/qa/funded-lanes/make_campaign.py \
  --source-root /absolute/new-api --candidate /absolute/output/gateway \
  --seed /absolute/output/funded-seed --go /absolute/runtime/go/bin/go \
  --runtime-root /absolute/runtime --projector /absolute/output/projector \
  --exporter /absolute/output/exporter \
  --clickhouse /absolute/runtime/clickhouse-common-static-26.11.12.3/usr/bin/clickhouse \
  --root /absolute/evidence/funded-fault \
  --output /absolute/evidence/funded-fault-config.json \
  --profile steady --acceptance \
  --fault-service clickhouse --fault-at-seconds 600 --fault-duration-seconds 10
```

fault controller 核验旧 PID/start ticks/executable，记录实际 SIGKILL 退出、连接拒绝、重启同一二进制及原 CH 数据保留。它还保存停机期间真实 `insert_unconfirmed` 的原 request ID，最终检查新 claim generation、自然 lease/retry deadline 和同一 payload 的成功 ACK。它不改 owner、金额、lease 或 retry 字段。

也可指定 `gateway`、`worker`、`exporter`。gateway 中断后，没有终态使用证据的 `dispatched/unknown` owner 会保留 escrow；`drain.py` 会准确报告未决原 ID，避免把 TTL 当成释放资金的理由。

## 核对与观察

`check.py` 在 `acceptance.json` 中分别保存以下结果：

- **固定到达/传输：** 每个计划序号、唯一 first attempt、实际发出时间、SSE 首内容、终止帧/usage/`[DONE]`、gateway ID、同一个 upstream attempt ID、实际 120 秒时长。
- **稳态性能：** 每 20 秒窗口、warmup 后的每个 cohort 完成率、端到端 p95、首内容及终态超过原 upstream 的逐请求耗时、native headers 等待、积压斜率、到达后排空数量。拒绝 generator 丢请求、超时追赶和重试降低分母。
- **逐笔资金：** 原 owner 的 user/Key/source/lane generation、原始 hold、terminal usage、settlement/cancellation event、grant 两侧守恒、allocation/return ledger、root wallet 和 Key remaining/used 守恒。
- **统计与 PG/CH：** lane applied/totals/pending、普通 log、generic outbox/applied/buckets/delivery、CH raw/canonical/conflicts；重复 raw 回放只能重复完全相同的 tuple。
- **真实调用观察：** funded 请求逐 ID 的 reserve/dispatch/observe/settle、根钱包/Key 写锁次数、结算队列等待；ordinary batch 的原 ID、实际 batch size、SQL/钱包/Key 锁计数和分摊；实际 SQL pool identity、连接等待和 in-use 峰值。
- **来源：** clean source SHA、Go build settings、实际运行二进制 hash、配置 hash、原生进程身份和故障时钟。短诊断、dirty tree 或缺一项证据均不能变成最终正式通过。

`export.py` 从实际拥有的 PG identity 中，以单个 repeatable-read/read-only snapshot 导出 raw rows。逐 ID JSONL 默认使用 gzip level 1；正式 profile 的 gateway/worker stdout 同样流式压缩，保存全部实际字节及每个进程的字节数、SHA-256；诊断可显式加 `--compress-logs`。排空并关闭 grant 后，先停止应用/消费者、完成日志压缩，再导出一致快照。PG 采样记录库大小、WAL 大小和磁盘余量，失败采样及 deadlock 会阻止通过。所有 private config、凭据和 raw evidence 限定为当前 fixture 使用。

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

自测的变异案例覆盖丢到达、重试、短流伪装、全成功但积压增长、原 Key 交换、lane 静默回退、根锁证据缺失、归还 receipt 缺失、CH 复制 hash 后改 payload、以及仅普通钱包 outbox 冒充完整 lane 历史。`smoke.py` 的结果固定声明 `gateway_qualified: false`，单独验证隔离基础设施与 mock 的真实 HTTP/SSE 协议。
