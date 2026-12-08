# 速度优先计费验收

此目录的脚本只连接自己创建的 loopback 测试实例。使用 PostgreSQL 18.6、Redis 8.8.0 和仓库指定 Go 版本。`fixture.sh` 不安装依赖；通过参数传入二进制目录。

## 聚焦测试

在同一个 shell / 执行会话中启动依赖、执行测试并关闭依赖。部分执行环境会隔离每个命令的网络命名空间，另一个会话不能连接先前会话的 `127.0.0.1`。

```bash
set -euo pipefail
# 从仓库根目录执行，将路径换成自己的绝对路径。
qa_data=/absolute/path/to/new-fixture
qa_pg=/absolute/path/to/postgresql-18.6/bin
qa_redis=/absolute/path/to/redis-8.8.0/bin
fixture=ops/qa/soleapi-speed-first/fixture.sh
"$fixture" start --data-dir "$qa_data" --pg-bin "$qa_pg" --redis-bin "$qa_redis"
trap '"$fixture" stop --data-dir "$qa_data" --pg-bin "$qa_pg" --redis-bin "$qa_redis"' EXIT
source "$qa_data/env.sh"
export TEST_POSTGRES_DSN="$TEST_SERVICE_POSTGRES_DSN"
GOMAXPROCS=2 GOGC=30 GOMEMLIMIT=1200MiB \
  go test -p 1 -tags api_only -count=1 -json -run '^TestSpeed' \
  ./model ./service ./relay/helper . > "$qa_data/tests.json"
```

测试覆盖异步事件批量扣账、重放、回滚、退款、负余额充值、模式切换、订阅周期、Redis 冻结/故障/恢复、展示日志故障、配置负缓存和统计读取。`-p 1` 限制大测试包的编译峰值；它不改变被测 Worker 的并发实现。

## 固定到达率测量

`run.sh all` 在一个执行会话中完成独立依赖启动、速度模式迁移、合成用户与 Key、scoped PAT、网关、两段负载和排空。使用全新证据目录；二进制必须从当前已提交的干净源码构建，脚本检查网关和 seed 的 Go VCS revision，并保存二进制 SHA256。

```bash
# 在已提交的仓库根目录构建；产物目录放在仓库外。
qa_go=/absolute/path/to/go/bin/go
qa_bin=/absolute/path/to/binaries
qa_pg=/absolute/path/to/postgresql-18.6/bin
qa_redis=/absolute/path/to/redis-8.8.0/bin
qa_out=/absolute/path/to/new-evidence
mkdir -p "$qa_bin"
qa_revision=$(git rev-parse HEAD)
qa_version="speed-first+g${qa_revision:0:12}"
GOMAXPROCS=2 GOMEMLIMIT=1200MiB "$qa_go" build -p 1 -buildvcs=true -tags api_only \
  -ldflags "-X github.com/QuantumNous/new-api/common.Version=$qa_version" -o "$qa_bin/new-api" .
GOMAXPROCS=2 GOMEMLIMIT=1200MiB "$qa_go" build -p 1 -buildvcs=true -tags core_upgrade_qa \
  -o "$qa_bin/seed" ./ops/qa/core-upgrade
bash ops/qa/soleapi-speed-first/run.sh all \
  "$qa_bin/new-api" "$qa_bin/seed" "$qa_pg" "$qa_out" "$qa_redis" "$qa_go"
```

默认采用 combined 进程、`GOMAXPROCS=4`，主库连接池上限 50、空闲 20，日志使用同一个隔离 PG 数据库的独立连接池，上限 8、空闲 4。第一段 60 秒发送热账户 10,000 RPM 和普通账户 60 RPM，10% 热账户请求保持两秒流。10,060 次原始请求全部成功后进入第二段：持续 300 秒，仍为 10,000 + 60 RPM，10% 请求保持 120 秒流，普通用户每秒请求一次自己的统计。

脚本记录实际文件描述符 soft/hard 上限，只调整到现有 hard limit 允许的值。默认长流阶段需要至少 8,192 个文件描述符；低于该值时第二段使用 5% 长流并记录实际配置，低于 4,096 时停在已完成的第一段。PG 保留 fsync、synchronous_commit 和 full_page_writes；Redis 使用 AOF everysec。

`seed-dashboard.py` 生成普通用户的 `usage:read` PAT 和管理员的 `log:read`、`billing:read` PAT。`background-stat.py` 对普通用户自己的 `/api/log/self/stat` 每秒发一次请求，记录响应、延迟和统计值。`status-snapshot.py` 在负载前后读取批结算、队列、丢弃及连接池指标。`accounting-snapshot.py` 导出钱包、Key、receipt、15 分钟 UTC 桶、展示日志和旧统计表汇总，并输出限定合成用户的逐请求 receipt CSV gzip，字段不含凭证明文或事件 payload。

运行结束后保留 `phase60/`、`phase300/` 的 client/mock 原始记录及汇总、普通用户后台查询记录、前后账务与状态快照、Redis XLEN/XPENDING/DLQ 结果、源码 revision 和构建信息。`archive-evidence.py` 将 client/mock/stat JSONL 压缩为 gzip 并写 SHA256 清单，保留原始文件。`fixture.private.json` 和 `session-secret.private` 保持 0600 权限，不提交。

### 完成条件与失败证据

参数化脚本在 2026-12-08 首次测量结束后增强了完整性校验。该次测量的历史归档保持原样；本次增强只做静态语法检查，没有重新运行应用或压测。

第二阶段必须完成 50,300 次首次成功、零重试、零漏发、客户端排空，以及 300 次成功的普通用户统计查询，结果写入 `phase300/validation.json`。`status-snapshot.py --wait-drain` 同时等待已结算/去重事件覆盖已入队事件、采样 pending 和 stream 长度为零、展示日志 pending 为零；15 秒未满足时保留最后快照并非零退出。结算失败、lost、死信、冻结释放错误、展示日志丢弃/失败计数以独立健康结果记录，非零时返回失败，不把这些错误计数当作排空判定。

关闭网关后，脚本再次读取真实 Redis XLEN、XPENDING 和死信长度，三项均为零才通过，并写 `redis-validation.json`。网关关闭结果保存为 `gateway-shutdown.json`；180 秒超时后强制 KILL 或进程非零退出均使运行失败。退出清理保存 `supervisor-shutdown.json`，依赖关闭失败同样保留非零退出状态。

### 单独使用负载器

`load.sh` 复用 `../core-upgrade/harness.py` 的独立到达时钟、首次请求、无重试、模拟上游 ID 记录。默认是热账户 10,000 RPM、普通账户 60 RPM、60 秒、每十笔一条两秒流。配置通过 `SPEED_RPM`、`SPEED_CONTROL_RPM`、`SPEED_SECONDS`、`SPEED_STREAM_SECONDS` 和 `SPEED_LONG_EVERY` 调整。

输出估价对照使用 `SPEED_REQUEST_MAX_OUTPUT_TOKENS=131072`，让客户端发送较高上限；分别以 `SPEED_BILLING_OUTPUT_ESTIMATE_TOKENS=4096` 与 `131072` 启动同一个网关二进制。模拟上游仍返回 16 个实际输出 token，且原始 mock 记录保存收到的 `max_tokens`，可以核对上游参数未被估价改写。旧默认请求上限为 16，不能用于判断 4096 与 128k 估价的差异；原有历史证据保持原值。

在同一会话中用测试模式的网关初始化 fixture schema，再用 `go build -buildvcs=true -tags core_upgrade_qa ./ops/qa/core-upgrade` 生成的 seed 创建合成用户、Key、价格和 loopback 渠道。seed 仅接受 `postgres://qa@127.0.0.1:56561/coreupgrade?sslmode=disable`，网关和 mock 端口分别是 56563、56564。所有 Key 均写入本机权限为 0600 的私有 fixture JSON；不提交这个文件。

```bash
# 在已经启动 fixture 和速度模式网关的同一会话中：
ops/qa/soleapi-speed-first/load.sh mock /absolute/path/to/evidence &
mock_pid=$!
ops/qa/soleapi-speed-first/load.sh load /absolute/path/to/evidence /absolute/path/to/fixture.json
python3 ops/qa/soleapi-speed-first/summary.py /absolute/path/to/evidence
kill -TERM "$mock_pid"
wait "$mock_pid" || true
```

长流测量使用 `SPEED_SECONDS=300 SPEED_STREAM_SECONDS=120`，同时用普通用户凭证每秒读取一次自己的统计。对照用户和后台请求单独统计。停止到达后等待长流、账务队列和日志队列排空，再导出账务、Key 与统计桶以及 Redis XPENDING/XLEN。

汇总必须保留首次失败、实际持续时间、客户端调度丢失、p95/p99 和上游原始 ID 匹配数量。`summary.py` 的 gateway 首字节额外耗时通过客户端首字节耗时减去匹配 mock 的首字节耗时计算，包含本机客户端调度和网络开销。`api_only` 构建用于后端验收，结果不包含前端资源交付性能。
