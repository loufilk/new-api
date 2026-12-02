# 多分片基础设施候选：隔离验证，不是生产切换脚本

2026-11-30 核对官方稳定版：**PostgreSQL 19.0、Redis 8.12.0、ClickHouse 26.9.42.15**。
`images.lock.json` 保存官方来源、Docker Hub multi-arch digest 和 amd64 manifest digest。
版本选择来自官方发布记录，不沿用历史 im.18 的版本号；**digest 已解析不等于镜像已运行通过**。

- PostgreSQL：[支持版本](https://www.postgresql.org/support/versioning/)，[大版本升级](https://www.postgresql.org/docs/19/upgrading.html)。18 → 19 必须另行 dump/restore 或 pg_upgrade；禁止只换镜像后复用原数据目录。
- Redis：[8.12.0 release](https://github.com/redis/redis/releases/tag/8.12.0)。此处只做隔离实例，不改线上限额、缓存和持久化。
- ClickHouse：[26.9.42.15 stable](https://github.com/ClickHouse/ClickHouse/releases/tag/v26.9.42.15-stable)。它是最新 stable，不声称是 LTS。

## 已实现 / 尚未实现

已实现：新项目名、新命名卷、仅 loopback 端口、内部网络、固定资源限制、必填合成密码和版本 digest 的三服务隔离配置；真实 native 服务验证工具；合成 PG 大版本迁移复现工具。

**没有**改变根目录生产 Compose，没有复用生产卷，没有下载生产备份，没有部署或购买资源。没有将分片日志直接接入 CH，没有改变扣费、限流、资金权属或请求重发语义。

源码核查说明：

1. 普通路径已有 `model/main.go` 的 `LOG_SQL_DSN=clickhouse://...` 支持和 `model/clickhouse_log_test.go`，`controller/access_token_audit_test.go` 有真实 CH 审计测试。
2. `model/log.go:createLog` 当前是直接 `LOG_DB.Create`，**不是**可靠异步 outbox。仅切换 `LOG_SQL_DSN` 不等于热路径去库或异步。
3. `model/enterprise_lane_usage_projection.go` 明确拒绝非空 `LOG_SQL_DSN`，依赖同 PG 事务。`model/lane_billing_usage_outbox_dev.go` 的 dev 双库投影依赖 PG 目的端日志+收据事务。CH 不提供同样的约束，不能替换。
4. 此配置的 ClickHouse 因此只是 **opt-in analytics 基础设施 / 既有普通审计适配器测试**，默认不启动、不接分片记账。不能把测试服务存在写成全站分析已上线。

## Docker 路径（需实际 Docker 引擎）

```bash
# 在隔离机器使用，每个密码独立随机生成。不是生产密码。
export LAB_POSTGRES_PASSWORD="$(openssl rand -hex 24)"
export LAB_REDIS_PASSWORD="$(openssl rand -hex 24)"
export LAB_CLICKHOUSE_PASSWORD="$(openssl rand -hex 24)"
export LAB_ISOLATED_ONLY=yes

docker compose -p newapi-shards-lab -f ops/isolated/shards-stack/compose.yaml config --quiet
docker compose -p newapi-shards-lab -f ops/isolated/shards-stack/compose.yaml up -d --wait postgres redis
ops/isolated/shards-stack/smoke-compose.sh

# 可选 CH 基础设施，NOT LOG_SQL_DSN 替换：
docker compose -p newapi-shards-lab -f ops/isolated/shards-stack/compose.yaml --profile analytics up -d --wait clickhouse
LAB_ANALYTICS=yes ops/isolated/shards-stack/smoke-compose.sh

# 停止服务，保留命名卷和证据；不自动 down -v。
docker compose -p newapi-shards-lab -f ops/isolated/shards-stack/compose.yaml --profile analytics stop
```

初始约束：PG 2 CPU/768MiB/max_connections160，Redis 1 CPU/256MiB/maxmemory128MiB/noeviction，CH 2 CPU/2GiB。仅是可启动的隔离预算，**不是**10k并发容量承诺。PG `fsync/synchronous_commit/full_page_writes=on`；Redis AOF `appendfsync=always`。变更这些参数的性能数据必须另列，不可冒充同条件对比。

## 无 Docker：native 单命令隔离路径

某些云端工具每次命令拥有不同 network/PID namespace，上一条命令启动的 localhost 服务无法供下一条连接。因此 `run-native.sh -- command` 在同一命令中启动服务、运行测试、优雅停止，保留全部新数据目录和日志。**不要向外转发这些测试端口**。

Debian 13 amd64、gcc/make/curl/dpkg-deb 与 PG 所需系统库已存在时，可下载经过 SHA256 锁定的官方 PG19 包和 Redis8.12 源码，不安装系统软件：

```bash
export LAB_NATIVE_ROOT=/absolute/new/empty/path/native-stack
ops/isolated/shards-stack/fetch-native.sh
export LAB_PG_BIN="$LAB_NATIVE_ROOT/pg19/usr/lib/postgresql/19/bin"
export LAB_PG_LIB="$LAB_NATIVE_ROOT/pg19/usr/lib/x86_64-linux-gnu"
export LAB_REDIS_BIN="$LAB_NATIVE_ROOT/redis8.12/src"
# 该目录必须预先创建在有空间的磁盘上。默认 /tmp 可能是 tmpfs，仅可诊断，不能当持久盘性能结论。
export LAB_WORK_ROOT=/absolute/existing/disk-backed/evidence-directory
ops/isolated/shards-stack/run-native.sh -- bash -c \
  '"$LAB_PG_BIN/psql" "$LAB_POSTGRES_DSN" -c "SELECT version();"'
```

runner 导出 `LAB_ROOT`、`LAB_POSTGRES_DSN`、`LAB_PG_PORT`（默认55439）和可选 `LAB_REDIS_DSN`（56389）。默认创建 `owner_treasury_child_test runtime_compat runtime_compat_log`；通过 `LAB_DATABASES` 指定合成数据库名。日志记录实际版本、文件系统、持久性和命令。native 未设置容器 CPU/memory 上限，不能直接拿来替代 Compose 资源限制下的容量结果。PG trust/Redis 无密码只限该命令空间的127.0.0.1，禁止当生产配置使用。

同环境比较 PG18.6 与 PG19，只切 `LAB_PG_BIN`/`LAB_PG_LIB`；每次是新数据库，同样的 workload、资源、Go池大小、并发上限和持久性。更改分片数与数据库版本应分别比较，避免混淆收益归因。

### 合成 PG18 → 19 大版本演练

```bash
export LAB_PG18_BIN=/path/to/pg18/usr/lib/postgresql/18/bin
export LAB_PG18_LIB=/path/to/pg18/usr/lib/x86_64-linux-gnu
export LAB_PG19_BIN="$LAB_PG_BIN"
export LAB_PG19_LIB="$LAB_PG_LIB"
ops/isolated/shards-stack/rehearse-major-upgrade.sh
```

生成1000条长字段报表样本及 bigint 钱包、JSON权限样本，使用PG19 pg_dump导出PG18、恢复到全新PG19，逐行比较JSON和SHA。它验证工具/字段兼容性，**不是 NewAPI 应用升级验收，也不是生产规模迁移/锁等待**。不会把源数据文件直接交给PG19。

### ClickHouse native 兼容性测试

官方 `clickhouse-common-static-26.9.42.15-amd64.tgz` 可从 [官方包库](https://packages.clickhouse.com/tgz/stable/clickhouse-common-static-26.9.42.15-amd64.tgz)取得；校验值见本目录 `validation.json`。解压 `usr/bin/clickhouse` 后：

```bash
export LAB_CLICKHOUSE_BIN=/absolute/path/to/clickhouse
ops/isolated/shards-stack/run-clickhouse-native.sh -- \
  go test -p 2 ./controller -run '^TestIndependentAuditLogStores$/clickhouse/' -count=1 -timeout=10m
```

该命令只有隔离 ClickHouse fixture，测试内部使用隔离 SQLite 作为主库；不是“PG分片账本→CH可靠消费”的验收。

## 目标架构边界

`CDN/WAF/LB → 多个 Go gateway → PostgreSQL 账本 + Redis 协调 → 异步 CH分析 → 对象存储归档`

- 网关：状态/鉴权变更必须跨节点失效；SSE排空与在途结算不因切换丢失。
- PG：资金真实来源、预留、结算、幂等请求身份与恢复凭据保持权威。Redis预测额度只能在已授权预算和明确故障语义下优化，不能以Redis丢失或队列重放制造余额。
- Redis：缓存、限流、可验证的短期协调；故障时不得自动重复模型请求、重复扣费或放行已撤销Key。
- CH后续接线：仅从已提交PG财务收据/持久outbox导出不可变usage事件；固定request_id+schema版本+payload_hash；重试幂等且不触发资金操作，冲突进入核查。服务不可用只增加可观测积压，不能阻塞在途结算；保留重放所需PG证据，不静默丢弃账务审计。
- ClickHouse `ReplacingMergeTree` 不提供写入唯一约束，不能把“最终合并去重”当即时exactly-once。若用异步插入，`wait_for_async_insert=1` 仍仅是该存储接收确认，不是跨PG事务原子提交。[官方说明](https://clickhouse.com/docs/operations/settings/settings#wait_for_async_insert)
- R2/其他对象存储仅归档/备份（快照+WAL/可验证清单、独立密钥、恢复演练），不做余额锁或热路径；本轮不创建账户、不买资源、不上传真实数据。

## 最小验证

```bash
python3 ops/isolated/shards-stack/test_stack_contract.py
bash -n ops/isolated/shards-stack/*.sh
```

实际跑过与未跑过的项目必须分别记录在 `validation.json`；应用性能与账务验收以统一候选SHA的独立QA报告为准。
