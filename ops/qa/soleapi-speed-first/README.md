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

`load.sh` 复用 `../core-upgrade/harness.py` 的独立到达时钟、首次请求、无重试、模拟上游 ID 记录。默认是热账户 10,000 RPM、普通账户 60 RPM、60 秒、每十笔一条两秒流。配置通过 `SPEED_RPM`、`SPEED_CONTROL_RPM`、`SPEED_SECONDS`、`SPEED_STREAM_SECONDS` 和 `SPEED_LONG_EVERY` 调整。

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
