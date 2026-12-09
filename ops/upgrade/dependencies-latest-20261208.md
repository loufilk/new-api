# im.25 最新稳定依赖试验与数据库升级边界

版本：`v1.0.0-rc.51.chuanapi.im.25`。应用基线为已合并到 `main` 的
`4560bf01ced6ed4499736e7abefe51f6317070d1`；候选在独立依赖分支验证。

本轮目标是 PostgreSQL **19.0**、Redis **8.12.1** 及当前稳定客户端依赖。
PostgreSQL 18.6 保留为原数据库基线，18.7 用作同主版本对照。现有已安装计费
gate 的 Redis 实例继续保留：更换或重启该实例会触发持久化的 `run_id` 围栏，
需要单独的责任核对与恢复能力。

## 1. 已核实的版本和固定镜像

以下版本在 2026-12-08 从官方发布页面、源包目录和镜像仓库核实。
镜像摘要是 Docker Registry v2 返回的多平台索引摘要，完整查询记录见
[配置来源记录](../qa/dependencies-latest-20261208/config-source-versions.json)。

| 组件 | 原基线 / 原开发配置 | 本轮目标 | 官方依据 |
| --- | --- | --- | --- |
| PostgreSQL | 生产验证基线 18.6；开发配置 18.7 | 19.0，2026-11-19 发布 | [版本政策](https://www.postgresql.org/support/versioning/)、[19 发布说明](https://www.postgresql.org/docs/19/release-19.html) |
| PostgreSQL 同主版本对照 | 18.6 | 18.7 | [18.7 源包](https://ftp.postgresql.org/pub/source/v18.7/) |
| Redis Open Source | 生产验证基线 8.8.0；开发配置 8.10.3 | 8.12.1，2026-12-04 发布 | [8.12.1 发布说明](https://github.com/redis/redis/releases/tag/8.12.1)、[官方下载目录](https://download.redis.io/releases/) |
| go-redis | v9.23.0 | v9.24.1 | [客户端发布说明](https://github.com/redis/go-redis/releases/tag/v9.24.1) |
| Go 构建工具链 | 1.27.4 | 1.27.4 | [Go 官方下载](https://go.dev/dl/) |
| Bun | 1.4.4 | 1.4.5 | [官方发布](https://github.com/oven-sh/bun/releases/tag/bun-v1.4.5) |
| Node.js | 26.13.1 | 26.14.0 LTS | [官方版本索引](https://nodejs.org/dist/index.json) |

用于新建隔离环境的完整镜像引用：

```text
postgres:19.0-alpine@sha256:5486f5ec5895b1865a92723024e364ed90d09f3def5380251a0523df50608baa
postgres:18.7-alpine@sha256:4239b4eefbca93fc6c8acc998198c6fdccfdf74d1c05f4aebf882998bdc01411
redis:8.12.1-alpine@sha256:87c61606a75b9881ae72965b6c1e3a6d676294877cad108035812c34b06b7434
```

18.6 的历史镜像摘要和旧验收记录保留原值。CI 新增三组 PostgreSQL 对照，
每组固定使用 Redis 8.12.1，以便比较数据库主版本的影响；原 18.6 / Redis
8.8.0 的生产验证证据仍单独保存。

## 2. 新建环境与存量数据

开发 Compose 已使用 PostgreSQL 19.0 和独立卷 `dev_pg19_data`。已有
`dev_pg18_data`、旧 `dev_pg_data` 都应保留。第一次启动新卷得到的是新数据库，
要保留旧开发数据，应先导出、再恢复到新卷。

```sh
docker compose -f docker-compose.dev.yml config
docker compose -f docker-compose.dev.yml up -d --build
```

正式 Compose 的镜像仍由 `POSTGRES_IMAGE` / `REDIS_IMAGE` 显式提供。
更新示例文件不会修改现有安装的环境变量或存储。新建官方 PostgreSQL 19
环境将卷挂载到 `/var/lib/postgresql`，容器实际 `PGDATA` 为
`/var/lib/postgresql/19/docker`。该布局继承了 PostgreSQL 18 起的官方镜像约定，
见[镜像存储说明](https://github.com/docker-library/docs/blob/master/postgres/README.md#pgdata)。

对于已有安装，先记录当前镜像摘要、`PGDATA`、卷挂载及主库/日志库的位置，
再决定迁移方式。直接让 PostgreSQL 19 打开 18.x 的数据目录不能完成升级。

## 3. PostgreSQL 的两条升级路径

### 18.6 → 18.7：同主版本对照

官方允许同主版本的次版本更新复用数据目录。本轮在独立 18.7 实例运行相同
schema、结算和热切换合同，并保留 18.6 的对照结果。实际替换服务端二进制时，
仍要先停止应用写入、正常停止 PostgreSQL，保留可恢复备份，再启动新版本。

### 18.6 → 19.0：主版本迁移

官方要求使用 dump/restore、`pg_upgrade` 或逻辑复制。
本轮采用 **独立新集群 + dump/restore**，主库和日志库分别导出、分别恢复：

1. 在拥有明确 fixture 标记的回环环境中，用精确基线应用创建 18.6 数据库，
   写入合成历史钱包、Key、任务及日志数据。
2. 正常停止基线应用，确认退出和持久化完成。保持共享 Redis 进程运行，防止
   PostgreSQL 导出期间还有其他网关、任务轮询器或结算 worker 修改相关责任。
3. 用 PostgreSQL 19 的 `pg_dump` 导出这两个 18.6 数据库，向全新 19.0 集群
   的两个独立数据库执行 `pg_restore`。保留导出文件和原 18.6 数据目录。
4. 候选应用执行两次受管迁移，再启动服务；对比历史行、金额列、索引、约束、
   唯一性和主/日志库分离，验证登录与双向模式切换。
5. 应用重启后检查控制 revision、账户 generation 和原义务仍可恢复。

现有演练入口为
[verify_upgrade.py](../qa/dependencies-latest-20261208/verify_upgrade.py)。它要求
`fixture-owner` 内容为 `soleapi-speed-first-loopback-v1`，仅连接固定回环地址，
并在每次运行中创建独立命名的主库、日志库。参数使用已构建的两个应用二进制
和各自 PostgreSQL 工具目录：

```sh
python3 ops/qa/dependencies-latest-20261208/verify_upgrade.py \
  --fixture-root "$DEPENDENCY_FIXTURE_ROOT" \
  --baseline "$BASELINE_APP_BINARY" \
  --candidate "$CANDIDATE_APP_BINARY" \
  --baseline-pg-bin "$BASELINE_PG_BIN" \
  --candidate-pg-bin "$CANDIDATE_PG_BIN" \
  --redis-db 8
```

该命令由持有上述隔离实例的监督进程执行；默认端口是 18.6 `56571`、19.0
`56561`、Redis `56562`、应用 `56564`。不同网络命名空间中的回环地址互不相通，
因此不能在另一执行会话中直接复用这些端口。

PostgreSQL 19 的兼容检查重点如下：

- 服务端强制 `standard_conforming_strings=on`。旧导出若依赖关闭此选项，
  应改用 19 的导出工具重新生成；本轮用 19 工具导出。
- 原 `io_workers` 参数被新的 I/O worker 参数替代；已有自定义配置需逐项
  检查，不能完整照搬 18 的配置文件。
- `max_locks_per_transaction` 默认值由 64 变为 128，同时锁容量计算改变；
  已有显式锁配置需要重新检查实际容量。
- MD5 密码认证增加告警。新环境沿用官方镜像的 SCRAM 默认值，现有认证方式
  应随连接合同核实。

这些差异来自 [PostgreSQL 19 迁移说明](https://www.postgresql.org/docs/19/release-19.html#RELEASE-19-MIGRATION)。

## 4. Redis 与计费 gate：先保留身份，再安排引擎迁移

热切换的账户注册与异步待结算责任存在共享 Redis；PG 中的
`billing_mode_redis_fences` 保存 Redis 进程 `run_id` 和 namespace。
启动检查以及每次准入 Lua 都会核对实际进程身份。这使 Redis 恢复旧快照或
丢失注册成员时，系统不会把未知责任误判为空闲。

| 当前状态 | 本轮可以执行的操作 |
| --- | --- |
| 全新主库、全新 Redis，尚未安装 gate | 先建立 Redis 8.12.1 和 PG19，再迁移和安装兼容应用 |
| 已安装 gate，升级应用依赖或迁移 PostgreSQL | 保留同一 Redis 进程和完整 keyspace，停止全部应用写入后完成 PG 一致性迁移，再恢复服务 |
| 已安装 gate，计划重启或替换 Redis | 单独进入引擎恢复准备；当前版本没有已验证的持久 fence 重绑定流程，应保留原实例 |
| Redis 已重启、hash 缺失或身份不匹配 | 保留 PG 和 Redis 现场及备份，按阻塞原因核对责任；账户准入会拒绝跨身份继续 |

即使账户目标已设为 `strict`、页面暂时没有活跃请求，已安装的 gate 仍绑定
Redis 身份。关闭 `BILLING_HOT_SWITCH_ENABLED` 会被已安装状态检查拒绝。
删除 fence、账户 hash、unknown 成员，或等待过期，都不能作为升级步骤。

后续真正支持 Redis 引擎替换，需要证明所有旧入口已退出，核对 HTTP/异步任务/
退款/Stream PEL/PG receipt 的原始责任，保留账户 generation 单调性，并提供
可审计的身份交接与中断恢复过程。本轮保持现有围栏，没有加入重绑定或清零入口。

因此，本轮的 PG18.6 → PG19 应用演练一直使用同一个 Redis 8.12.1 进程，
验证新客户端与新服务端的协议兼容；已有 Redis 8.8.0 gate 的原位引擎替换
仍需上述独立恢复流程。

Redis 协议回归覆盖 Lua 内 `INFO server`、账户 hash 完整性、代次切换与恢复、
Stream 的 `XGROUP` / `XREADGROUP` ACL、首次 pending 读取及 receipt 去重。
go-redis 升级保留应用现有 RESP2、禁维护通知/客户端 identity、超时/重试预算
与缓冲配置。Redis 8.10 修复过 Stream 读取的 ACL 旁路，8.12.1 又修复了高连接数
TLS 握手问题，故这些合同需在真实目标服务端重新执行，参见
[8.10 说明](https://redis.io/docs/latest/operate/oss_and_stack/stack-with-enterprise/release-notes/redisce/redisos-8.10-release-notes/)
和 [8.12.1 说明](https://github.com/redis/redis/releases/tag/8.12.1)。

## 5. 定向验证与证据位置

[依赖合同工作流](../../.github/workflows/dependencies-latest.yml) 对 PostgreSQL
18.6、18.7、19.0 各运行一次下列原有合同，固定 Redis 8.12.1，并保存实际服务端
版本、应用源码 SHA 和 JSON 测试结果：

- 主库/独立日志库迁移、重复启动和数据合同。
- 账户忙碌保持旧代次、未知责任、Redis 身份变化、双控制器并发、发布恢复、
  PG 回滚后的旧 gate 恢复，以及 fresh/upgrade/idempotency。
- Stream 消费权限被拒绝时启动失败、首批 pending 消息保留、旧队列恢复。
- 异步任务、违规费用和日志保持原始请求模式。

工作流会拒绝将关键原生测试的 skip 计为通过。源码/配置查证记录和本轮真实
测试结果统一保存在 [本轮 QA 目录](../qa/dependencies-latest-20261208/)。旧的
`billing-hot-switch`、`core-upgrade` 等结果继续记录各自当时的精确版本。

同一工作流另设 Ubuntu 原生任务，对 `tools/fingerprint-service` 执行完整
`go test ./...`，并显式要求三个 Unix socket 协议/权限/替换清理合同通过。
随后从相同源码构建独立服务，通过实际 Unix socket 执行主程序的 SDK 身份、
就绪和分析合同；关键测试跳过也会失败。该任务使用本地合成数据和临时
socket，不依赖部署环境或生产凭据。

全应用演练支持显式传入 `--binary`，配合 `--check-frontend` 验证实际返回的
首页和入口脚本。结果记录 PostgreSQL / Redis 版本、应用二进制 SHA256 和
前端入口脚本 SHA256。主版本迁移脚本另记录两组 PostgreSQL 客户端工具的
实际版本。两个脚本均支持 `--redis-db`，用于区分同一隔离 Redis 进程中的
演练命名空间，继续要求独占 fixture 标记和回环地址。

### 原生隔离工具的官方来源

| 工具 | 源包 | 校验来源 |
| --- | --- | --- |
| PostgreSQL 18.6 | [tar.bz2](https://ftp.postgresql.org/pub/source/v18.6/postgresql-18.6.tar.bz2) | [SHA256](https://ftp.postgresql.org/pub/source/v18.6/postgresql-18.6.tar.bz2.sha256) |
| PostgreSQL 18.7 | [tar.bz2](https://ftp.postgresql.org/pub/source/v18.7/postgresql-18.7.tar.bz2) | [SHA256](https://ftp.postgresql.org/pub/source/v18.7/postgresql-18.7.tar.bz2.sha256) |
| PostgreSQL 19.0 | [tar.bz2](https://ftp.postgresql.org/pub/source/v19.0/postgresql-19.0.tar.bz2) | [SHA256](https://ftp.postgresql.org/pub/source/v19.0/postgresql-19.0.tar.bz2.sha256) |
| Redis 8.12.1 | [官方 full tar.gz](https://github.com/redis/redis/releases/download/8.12.1/redis-full-8.12.1.tar.gz) | [固定官方镜像源码的 REDIS_DOWNLOAD_SHA](https://github.com/redis/docker-library-redis/blob/cb520ee536b62299ffc018d052be8b1a82370d58/alpine/Dockerfile) |

本地工具安装在 `/workspace/scratch/newapi-toolchains/postgresql-<版本>/bin`
和 `/workspace/scratch/newapi-toolchains/redis-8.12.1/bin`。PostgreSQL 使用
OpenSSL、zstd、无 ICU/readline 的隔离构建；Redis 使用 TLS、libc allocator，
不构建未被应用使用的可选模块。构建依赖仅解压到独立目录，未修改系统软件包。
各源包 SHA256 和实际二进制版本记入
[原生工具来源记录](../qa/dependencies-latest-20261208/native-toolchain-sources.json)。

## 6. 模型指纹服务必须成对更新

主程序与独立服务共同固定官方 `github.com/Ikaleio/dubias/sdk/go v0.2.2`，
SDK 身份为 `f5eab0c409da9a8253b311f84d742cb5b993cd48`。就绪与分析响应都执行
精确身份校验。更新此分支时一并构建和分发 `tools/fingerprint-service`；
新旧 SDK 身份不一致时，模型指纹功能会拒绝调用。

来源和保留的许可证见
[UPSTREAM.md](../../tools/fingerprint-service/UPSTREAM.md)。客户端回归从服务
源码读取实际 SDK 身份，再经过正常就绪与分析接口验证，防止两个独立 Go
模块升级后失配。
