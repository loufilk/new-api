# model/AGENTS.md — 数据库、GORM 跨方言、IM21 迁移权限与 Redis 缓存规范

> **适用范围**：除 `model/` 外，触及迁移、SQL / GORM、行锁、连接池、IM21 角色、15 张报表视图基表、Redis / 内存缓存或批量刷库，必遵本文件与根 `AGENTS.md`。触及 `model/{pricing,model_pricing}*.go`、`balance_ledger*`、`speed_billing_*` 或结算**必读 `.agents/rules/billing.md`**。

## 一、PostgreSQL 18.6 验证范围与跨库兼容

生产基线 **PostgreSQL 18.6**，升级候选在隔离环境验 **18.7** 并对比 **18.6**；**严禁连生产库测试**。
- **实测收敛与兼容**：免跑 SQLite/MySQL/旧 PG 实测矩阵，但**代码须保三库兼容与回归测试**（SQLite / MySQL >=5.7.8 / PG >=9.6，`LOG_SQL_DSN` +ClickHouse；禁无降级单方言代码）。仅跑受影响契约测试/编译/类型检查，无残余风险免扫全仓或大范围 `-race`。
- **Schema 与驱动**：迁移在隔离 PG 同验**空库（fresh）**与**升级 + 连续两次重启幂等（upgrade & idempotency）**；GORM 核心与驱动属配套集，升级前核兼容并实库验证，记录库版本、命令与结果。

## 二、GORM 与跨方言 SQL 规范

- **GORM 优先**：用 `Create`/`Find`/`Where`/`Updates` 并由 GORM 托管主键，禁手写 `AUTO_INCREMENT`/`SERIAL`。
- **行锁必用 `lockForUpdate(tx)`**：`SELECT ... FOR UPDATE` **必调** `lockForUpdate(tx)`（MySQL/PG 加锁，SQLite 跳过）；**严禁用** GORM v1 `tx.Set("gorm:query_option", "FOR UPDATE")`（v2 静默忽略未加锁！）或散写 `clause.Locking{Strength: "UPDATE"}`。
- **裸 SQL 方言**：用 `common/database.go` 的 `common.UsingMainDatabase` / `UsingLogDatabase`（替代旧 `UsingPostgreSQL`/`UsingMySQL`/`UsingSQLite`）；列名 PG `"col"`、MySQL/SQLite `` `col` ``，保留字用 `model/main.go` `commonGroupCol`/`commonKeyCol`；布尔用 `commonTrueVal`/`commonFalseVal`；JSON 留 `TEXT` 回退，SQLite 加列用 `ADD COLUMN`（禁 `ALTER COLUMN`）。
- **禁布尔默认 Tag**：代码已赋默认值时免写 `gorm:"default:true"`（MySQL/PG 差异致重启 `AutoMigrate` 反复 `ALTER TABLE`），改在归一化/Hook/服务层赋值。

## 三、IM21 迁移、受限角色 `GRANT` 与只读报表视图

- **IM21 显式 `GRANT`（防 `42501` 崩溃）**：受管 PG 分离 owner（`SQL_MIGRATION_DSN`/`LOG_SQL_MIGRATION_DSN`）、DML 角色（`im21_serve_*`）与桥接角色（`im21_bridge_*`，nologin），**无 `ALTER DEFAULT PRIVILEGES`**。新表及 `serial`/identity 序列（`pg_get_serial_sequence`）必授权并用 `im21_serve_*` 在 `BEGIN/ROLLBACK` 内实测自增 `INSERT`：
  ```sql
  GRANT SELECT, INSERT, UPDATE, DELETE ON <new_tables> TO <im21_serve_role>, <im21_bridge_role>;
  GRANT USAGE, SELECT ON SEQUENCE <backing_sequences> TO <im21_serve_role>, <im21_bridge_role>;
  ```
- **`CORE_IM21_RELEASE_ID` 与回滚**：`CORE_IM21_MIGRATION_MODE`（`migrate`|`serve`）、`CORE_IM21_ROLLOUT_MODE`（`locked`|`active`）、`USER_GROUP_PRICING_ENABLED`（`migrate`/`locked` 为 `false`，`active` 为 `true`）。32 位小写 hex `CORE_IM21_RELEASE_ID`（`od -An -N16 -tx1 /dev/urandom | tr -d ' \n'`）绑定二进制摘要，**重编必换 ID 并重跑幂等 `migrate`**。`ops/upgrade/core_im21_guard.py rollback` 拒旧镜像降级，新模块靠开关（如 `CANVAS_LINK_ENABLED=false`）回滚并留新表/账本。
- **Worker Advisory Lock**：`NEWAPI_PROCESS_PROFILE=core-v1`|`speed-v1` 下 `worker` 持 PG 会话级锁 `classid=832653146`（连接池 >=2，**禁事务级连接池**）。
- **15 张报表视图基表 DDL 门禁**：只读视图依赖 `logs`、`balance_ledger`、`users`、`top_ups`、`redemptions`、`channels`、`tokens`、`checkins`、`referral_commissions`、`quota_data`、`abilities`、`user_subscriptions`、`subscription_orders`、`perf_metrics`、`tasks`；删/改名/改引用列类型会报错，迁移前必核对并同步更新视图（`newapi-ops-topology`）。

## 四、批量刷盘、计费写库优化与缓存陷阱

1. **主键排序刷盘**：高频统计（`token_routing_metrics`）有界内存聚合、按秒分批并**按主键排序**写库防 PG 死锁；单行约束错丢坏行记日志不堵后续；DB 瞬断留增量重试。
2. **计费写库零偏差**：不改金额/预扣/结算下优化写库（`speed_billing_inbox` `MaxIdleConns == MaxOpenConns`、微批、可选 group commit/settle linger，激进新开关默认关）前**必读 `.agents/rules/billing.md`**，以隔离回放逐请求、逐表（`logs`、`balance_ledger*`、`speed_billing_receipts`、`speed_billing_usage_buckets`、钱包差额）零偏差报告验证；改 Schema 或定价/预扣语义先请示。
3. **缓存与接口陷阱**：直改 SQL 用户角色/权限后删 Redis `auth:user:version` 与 `permission:user:revision`；直写库改渠道/模型配 `abilities` 并注意 `NODE_TYPE=slave` ~1m 缓存延迟；专属分组三步授权（入 `GroupRatio` -> `PATCH /api/option/group-catalog` 全目录+`revision` 标 `exclusive` -> `PUT /api/option/group-entitlements/<uid>`，直调 `PUT /api/option/` 报 `invalid public model lines`）；`PUT /api/channel/` 仅传变更字段且改 type 60/61 后回读插件绑定（防 `invalid api platform: 60`）。

## 五、本机一次性测试容器与 `TEST_*_DSN`

DB/缓存测试缺 DSN 静默 `SKIP`。在 `127.0.0.1` 随机端口起一次性容器（禁连远端/共享库）：
```bash
rg -n 'POSTGRES.*DSN|_TEST_DSN|TEST_POSTGRES|TEST_.*REDIS' <affected_dirs> -g '*_test.go'
# 常见：TEST_POSTGRES_DSN, TEST_POSTGRES_{LOG,ADMIN}_DSN, TEST_{AGENT,PARTNER}_MIGRATION_POSTGRES{,_18_6}_DSN,
# TEST_{IM21_GATE,PROCESS_ROLE,RESPONSES_WS,WALLET}_POSTGRES_DSN, TEST_REDIS_ADDR, TEST_AUTH_REDIS_DSN
pg_pw="$(openssl rand -hex 16)"
docker run -d --rm --name "newapi-test-pg186-$$" -p 127.0.0.1::5432 \
  -e POSTGRES_USER=newapi_test -e POSTGRES_PASSWORD="${pg_pw}" -e POSTGRES_DB=newapi_test postgres:18.6
docker run -d --rm --name "newapi-test-redis8-$$" -p 127.0.0.1::6379 redis:8
go test -v -count=1 <affected_packages> > "$test_log" 2>&1 && grep -c SKIP "$test_log"
~/.agents/skills/newapi-feature-delivery/scripts/baseline-diff.sh origin/main <affected_packages>
```
测毕 `docker rm -f`。
