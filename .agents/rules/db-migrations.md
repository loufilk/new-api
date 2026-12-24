---
trigger: model_decision
description: "Mandatory PostgreSQL 18.6/18.7 schema migration gates, IM21 restricted-role table/sequence GRANTs and CORE_IM21_RELEASE_ID rollout rules, 15 read-only reporting-view base tables, and speed_billing zero-drift DB write optimization checks."
---

# 数据库迁移、IM21 角色权限、视图基表与计费写库调优

## 一、隔离 PostgreSQL 迁移幂等验证

Schema 变更必在隔离 PG (基线 **`18.6`**，升级候选同验 **`18.7`**；**禁连生产库**) 同验：**空库 (`fresh`)** 与 **升级 + 连续两次重启幂等 (`upgrade & idempotency`)**；代码保 SQLite (`ALTER TABLE ... ADD COLUMN`，禁 `ALTER COLUMN`)、MySQL >=5.7.8、PG >=9.6 及 `LOG_SQL_DSN` (+ClickHouse) 兼容。

## 二、IM21 显式 `GRANT`、`CORE_IM21_RELEASE_ID` 与回滚

- **显式表与序列 `GRANT` (防 `42501` 崩溃)**：受管 PG 分离 owner (`SQL_MIGRATION_DSN`/`LOG_SQL_MIGRATION_DSN`)、DML 角色 (`im21_serve_*`) 与桥接角色 (`im21_bridge_*`, nologin)，**无 `ALTER DEFAULT PRIVILEGES`**。新表及 `serial`/identity 序列 (`pg_get_serial_sequence`) 必显式授权，并用 `im21_serve_*` 在 `BEGIN/ROLLBACK` 内实测自增 `INSERT`：
  ```sql
  GRANT SELECT, INSERT, UPDATE, DELETE ON <new_tables> TO <im21_serve_role>, <im21_bridge_role>;
  GRANT USAGE, SELECT ON SEQUENCE <backing_sequences> TO <im21_serve_role>, <im21_bridge_role>;
  ```
- **发布 ID 与回滚**：区分 `CORE_IM21_MIGRATION_MODE` (`migrate`|`serve`)、`CORE_IM21_ROLLOUT_MODE` (`locked`|`active`) 与 `USER_GROUP_PRICING_ENABLED` (`migrate`/`locked` 为 `false`，`active` 为 `true`)。32 位小写 hex `CORE_IM21_RELEASE_ID` (`od -An -N16 -tx1 /dev/urandom | tr -d ' \n'`) 绑定二进制摘要，**重编必换 ID 并重跑幂等 `migrate`**。`ops/upgrade/core_im21_guard.py rollback` 拒旧镜像降级，新模块靠开关 (如 `CANVAS_LINK_ENABLED=false`) 回滚并留新表/账本。`NEWAPI_PROCESS_PROFILE=core-v1`|`speed-v1` 下 `worker` 持 PG 会话级锁 `classid=832653146` (池 >=2，**禁事务级池**)。

## 三、15 张只读报表视图基表 DDL 门禁

下游只读视图依赖 **15 张基表**：`logs`, `balance_ledger`, `users`, `top_ups`, `redemptions`, `channels`, `tokens`, `checkins`, `referral_commissions`, `quota_data`, `abilities`, `user_subscriptions`, `subscription_orders`, `perf_metrics`, `tasks`。删/改名/改引用列类型会报错，迁移前必核对并同步更新视图 (`newapi-ops-topology`)。

## 四、`speed_billing` 计费写库优化零偏差门禁

不改金额/预扣/结算下优化写库 (`speed_billing_inbox` `MaxIdleConns == MaxOpenConns`、微批、可选 group commit/settle linger，激进新开关**默认关**) 前**必读 `.agents/rules/billing.md`**，以隔离回放产出逐请求、逐表 (`logs`, `balance_ledger*`, `speed_billing_receipts`, `speed_billing_usage_buckets`, 钱包差额) **零偏差报告**；改 Schema 或定价/预扣语义先请示。
