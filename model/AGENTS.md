# model/AGENTS.md — 数据库、GORM 跨方言、受管迁移、IM21 权限与 Redis 缓存规范

> **适用范围（强制门禁）**：除 `model/` 子树自动生效外，凡任务触及数据库 Schema 迁移、SQL / GORM 查询、行级锁、连接池、IM21 受管发布角色、下游只读报表脱敏视图依赖基表、Redis / 进程内缓存失效或后台指标批量刷库，动手前**必须**完整遵守本文件规范，并结合仓库根 `AGENTS.md` 执行。若触及定价模型表（`model/pricing*.go` / `model/model_pricing*.go`）、账本流水（`balance_ledger*`、`speed_billing_*`）或额度扣减结算，还**必须**完整读取 `.agents/rules/billing.md`。

---

## 一、ChuanAPI 生产数据库验证范围（PostgreSQL 18.6 基线 vs 三库代码兼容）

根据 2026-11-18 项目所有者指令，ChuanAPI 部署将 **PostgreSQL 18.6** 设为生产数据库基线；针对依赖升级候选，在隔离环境中验证受影响契约在 **PostgreSQL 18.7** 上的表现并与 **18.6** 基线对比。**严禁访问生产数据库执行测试。**

- **验证范围收敛（覆盖多库实测矩阵要求）**：在本部署分支上，**无需运行** SQLite、MySQL 或旧版本 PostgreSQL 的多数据库实测矩阵；但**代码层面仍须保留既有数据库驱动兼容支持与有用的回归用例**（主库同时兼容 SQLite、MySQL >= 5.7.8、PostgreSQL >= 9.6，独立日志库 `LOG_SQL_DSN` 额外兼容 ClickHouse；不得故意写入无跨库降级的单方言破坏性代码）。
- **聚焦受影响契约**：只运行与本次变更行为及直接受影响契约相关的回归测试、编译与类型检查；在没有明确残余风险时，不重复跑全仓测试套件、大范围 `-race` 或无关迁移矩阵。
- **Schema 变更必测项**：涉及表结构、索引、约束或迁移的变更，仍必须在隔离 PostgreSQL 实例上同时验证**空库全新初始化（fresh）**与**存量库升级及至少连续两次启动的幂等性（upgrade & idempotency）**。
- **驱动配套升级要求**：GORM 核心包与各数据库驱动包属于配套版本集，升级任一包前必须核查上游兼容性并按本节验证范围执行实库迁移与契约验证，在交付报告中记录确切数据库版本、执行命令与结果。

---

## 二、数据库与 GORM 跨方言编码规范

- **GORM 优先与主键托管**：优先使用 GORM 方法（`Create`、`Find`、`Where`、`Updates` 等），主键生成交由 GORM 处理，严禁手写 `AUTO_INCREMENT` 或 `SERIAL`。
- **`SELECT ... FOR UPDATE` 行锁强制使用 `lockForUpdate(tx)`**：
  - 在 `model/` 中构建带行锁的 GORM 查询时，**必须**调用共享辅助函数 `lockForUpdate(tx)`（对 MySQL / PostgreSQL 生成 `FOR UPDATE`，对不支持该语法的 SQLite 自动跳过）。
  - **严禁使用** GORM v1 遗留写法 `tx.Set("gorm:query_option", "FOR UPDATE")`（GORM v2 会静默忽略导致完全未加锁！），也禁止在各调用处重复散写 `clause.Locking{Strength: "UPDATE"}`。
- **手写裸 SQL 跨方言规则**：确需手写裸 SQL 时必须显式处理方言差异：
  - 主库与日志库方言判断分别使用 `common/database.go` 中的 `common.UsingMainDatabase(common.DatabaseTypePostgreSQL | common.DatabaseTypeMySQL | common.DatabaseTypeSQLite)` 与 `common.UsingLogDatabase(common.DatabaseTypeClickHouse | ...)`（注：代码库已统一收敛至 `UsingMainDatabase` / `UsingLogDatabase`，替代早期的 `common.UsingPostgreSQL` / `UsingMySQL` / `UsingSQLite` 全局布尔写法）。
  - 列名引用：PostgreSQL 用 `"column"`，MySQL / SQLite 用 `` `column` ``；保留字列（如 `group`、`key`）统一使用 `model/main.go` 的 `commonGroupCol`、`commonKeyCol`。
  - 布尔字面量统一使用 `commonTrueVal` / `commonFalseVal`。
  - 禁止无跨库降级地使用单方言特性（MySQL 专有函数、PG 专有操作符、无 `TEXT` 回退的 JSON 列类型、或 SQLite 不支持的 `ALTER COLUMN`——SQLite 迁移新增列须用 `ALTER TABLE ... ADD COLUMN`）。
- **避免 GORM 布尔默认 Tag**：当默认值已由代码逻辑保障时，避免在模型字段上写 `gorm:"default:true"` 等布尔默认 tag（MySQL 与 PostgreSQL 对布尔默认值的规范化差异会导致每次重启 `AutoMigrate` 反复执行 `ALTER TABLE`），优先在请求/模型归一化、Hook、构造函数或服务层赋默认值。

---

## 三、IM21 受管迁移、受限角色权限铁律与只读报表视图门禁

### 3.1 IM21 受限角色 `GRANT` 铁律（防 `42501` 权限缺失崩溃循环）

- 受管 PostgreSQL 部署实行迁移与运行时角色分离：owner 角色（仅用于 `migrate` 作业通过 `SQL_MIGRATION_DSN` / `LOG_SQL_MIGRATION_DSN` 执行 DDL）、受限运行时服务角色（`im21_serve_*`，仅 DML）与桥接角色（`im21_bridge_*`，nologin），且**未设置 `ALTER DEFAULT PRIVILEGES`**。
- 迁移新建任何表或 `serial` / identity 主键序列后，`im21_serve_*` 默认无任何访问权限（上线或副本实测会报 `SQLSTATE 42501` 崩溃循环）。新增表后必须在运维/发版清单中对新表及关联序列（用 `pg_get_serial_sequence` 确认）显式执行：
  ```sql
  GRANT SELECT, INSERT, UPDATE, DELETE ON <new_tables> TO <im21_serve_role>, <im21_bridge_role>;
  GRANT USAGE, SELECT ON SEQUENCE <backing_sequences> TO <im21_serve_role>, <im21_bridge_role>;
  ```
  并使用受限 `im21_serve_*` DSN 在 `BEGIN / ROLLBACK` 事务内实测自增主键 `INSERT`。
- **二进制摘要绑定的 `CORE_IM21_RELEASE_ID` 与回滚铁律**：
  - `CORE_IM21_MIGRATION_MODE`（`migrate` | `serve`）、`CORE_IM21_ROLLOUT_MODE`（`locked` | `active`）、`USER_GROUP_PRICING_ENABLED`（`migrate` 与 `locked` 阶段为 `false`，生产 `active` 阶段为 `true`）。
  - `CORE_IM21_RELEASE_ID` 为 32 位小写十六进制，迁移收据与**具体二进制摘要**强绑定；每次重新编译二进制都必须生成新 ID（无 `xxd` 时可用 `od -An -N16 -tx1 /dev/urandom | tr -d ' \n'`）并重跑幂等 `migrate`。
  - `ops/upgrade/core_im21_guard.py rollback` 默认拒绝任何原地旧镜像降级；新模块的回滚手段是其功能开关（如 `CANVAS_LINK_ENABLED=false`），新表与账本数据保留不动。
- **Worker 会话级 Advisory Lock 约束**：在 `NEWAPI_PROCESS_PROFILE=core-v1` / `speed-v1` 下，`worker` 角色通过 PostgreSQL 会话级 advisory lock（`classid=832653146`）保证单实例后台调度互斥，要求数据库连接池至少 2 个连接且**严禁走事务级（transaction-mode）连接池**。

### 3.2 下游只读报表脱敏视图耦合门禁（DDL 迁移避坑）

- 受管 PostgreSQL 实例在独立只读 schema 下针对以下 **15 张核心业务基表**建有脱敏报表视图：
  `logs`、`balance_ledger`、`users`、`top_ups`、`redemptions`、`channels`、`tokens`、`checkins`、`referral_commissions`、`quota_data`、`abilities`、`user_subscriptions`、`subscription_orders`、`perf_metrics`、`tasks`。
- **DDL 迁移门禁**：凡数据库迁移涉及删除、重命名或修改这 15 张基表上被下游只读视图引用的列（含列类型变更），PostgreSQL 执行 DDL 时会直接因视图依赖报错而失败；必须在迁移方案中提前核对下游视图定义并同步准备视图更新步骤（具体运维环境脚本与连接池注意事项参见本地 `newapi-ops-topology` 技能）。

---

## 四、高频批量写库、计费写库边界与 Redis / 内存缓存失效陷阱

1. **后台聚合指标按主键排序刷盘（防 PG 行锁死锁）**：
   - 高频路径统计（如 `token_routing_metrics`）应在内存中有界聚合（设容量上限防无界增长）并按秒分批刷库；**批次写入前必须按主键固定顺序排序**以消除 PostgreSQL 并发更新行锁死锁。
   - 若单条记录因约束被数据库拒绝，应丢弃坏行并记录日志，不得阻塞后续所有刷盘批次；若刷盘中途遭遇数据库瞬断，须保留尚未刷出的聚合增量待恢复后重试。
2. **计费热路径写库优化零偏差铁律**：
   - 允许在不改变任何计费金额、预扣逻辑与最终结算结果的前提下优化计费写库路径（如 `speed_billing_inbox` 连接池固定 `MaxIdleConns == MaxOpenConns`、微批合并、可选 group commit 与 settle linger；激进内存/延迟新开关默认关闭交付）。
   - 动手前**必须**完整阅读 `.agents/rules/billing.md`，并在隔离回放压测中用开关前后逐请求、逐表（`logs`、`balance_ledger*`、`speed_billing_receipts`、`speed_billing_usage_buckets`、钱包差额）完全一致的差分报告证明零账务偏差；Schema 变更或定价/预扣语义调整须事先请示用户。
3. **Redis 与本地缓存一致性常见陷阱（生产/副本/集成排障必查）**：
   - **直接 SQL 改用户角色/权限**：修改数据库后必须同步删除 Redis 中的 `auth:user:version` 与 `permission:user:revision` 键，否则鉴权层继续命中旧版本缓存。
   - **直接写库新增/修改渠道与模型**：必须确保存在匹配的 `abilities` 表记录，且注意 `NODE_TYPE=slave` 节点存在约 ~1 分钟的进程内渠道/能力缓存同步延迟。
   - **私有专属分组授权三步接口**：授予用户专属分组权限时，须先加入 `GroupRatio`，调用 `PATCH /api/option/group-catalog`（携带完整目录与当前 `revision`）标记 `exclusive`，再调用 `PUT /api/option/group-entitlements/<user_id>` 授权（直接用通用 `PUT /api/option/` 会报 `invalid public model lines`）。
   - **管理接口编辑异步任务渠道**：调用 `PUT /api/channel/` 时只提交需变更字段（如 `{id, models}` 或 `{id, setting}`，附带 `status` 等多余字段会报参数错误）；编辑 type 60/61 异步任务渠道后**必须回读确认任务插件绑定字段未丢失**（为空会报 `invalid api platform: 60`）。

---

## 五、本机一次性隔离 PostgreSQL / Redis 测试容器与 `TEST_*_DSN`

后端数据库与缓存集成测试在未导出对应 DSN 环境变量时会**静默 `SKIP`**（假绿灯）。实测前必须先在本机 `127.0.0.1` 随机隔离端口启动一次性容器，严禁连接任何远端或共享数据库：

1. **检索受影响测试所需的精确环境变量名**：
   ```bash
   rg -n 'POSTGRES.*DSN|_TEST_DSN|TEST_POSTGRES|TEST_.*REDIS' <affected_dirs> -g '*_test.go'
   ```
   常见变量包括：`TEST_POSTGRES_DSN`、`TEST_POSTGRES_LOG_DSN`、`TEST_POSTGRES_ADMIN_DSN`、`TEST_AGENT_MIGRATION_POSTGRES_DSN`、`TEST_PARTNER_MIGRATION_POSTGRES_18_6_DSN`、`TEST_PARTNER_MIGRATION_POSTGRES_DSN`、`TEST_IM21_GATE_POSTGRES_DSN`、`TEST_PROCESS_ROLE_POSTGRES_DSN`、`TEST_RESPONSES_WS_POSTGRES_DSN`、`TEST_WALLET_POSTGRES_DSN`、`TEST_REDIS_ADDR`、`TEST_AUTH_REDIS_DSN`。
2. **启动本机 Loopback 隔离 PostgreSQL `18.6`（及升级对比用 `18.7`）与 Redis `8` 一次性容器**：
   ```bash
   # 生成仅本次会话使用的随机临时口令，严禁硬编码固定生产口令
   pg_pw="$(openssl rand -hex 16)"
   docker run -d --rm --name "newapi-test-pg186-$$" \
     -p 127.0.0.1::5432 \
     -e POSTGRES_USER=newapi_test -e POSTGRES_PASSWORD="${pg_pw}" -e POSTGRES_DB=newapi_test \
     postgres:18.6
   docker run -d --rm --name "newapi-test-redis8-$$" \
     -p 127.0.0.1::6379 \
     redis:8
   ```
   通过 `docker port` 读取映射出的 `127.0.0.1:<port>`，导出受影响测试所需的 `TEST_*_DSN` / `TEST_REDIS_ADDR` 后执行：
   ```bash
   go test -v -count=1 <affected_packages> > "$test_log" 2>&1
   grep -c SKIP "$test_log"   # 逐项核实目标数据库用例均真实 PASS 而非被 SKIP
   ~/.agents/skills/newapi-feature-delivery/scripts/baseline-diff.sh origin/main <affected_packages>
   ```
   验证完毕后销毁一次性测试容器（`docker rm -f`）。
