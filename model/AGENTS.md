# model/AGENTS.md — 数据库兼容、GORM 跨方言、缓存与测试容器规范

> **范围**：除 `model/` 外，触及 SQL/GORM、行锁、批量刷库、Redis (`go-redis`)/内存缓存或 `TEST_*_DSN`，必遵本文件与根 `AGENTS.md` (Go `1.27.4` `for i := range n`/`range items`, `strings`/`bytes.SplitSeq`, `strings.{Cut,CutPrefix,CutSuffix}`, `slices.{Contains,ContainsFunc,Sort}`, `reflect.Pointer`, `common.Marshal`/`Unmarshal`/`UnmarshalJsonStr`/`DecodeJson`/`GetJsonType`)。触及 **Schema 迁移、IM21 `GRANT`/`CORE_IM21_RELEASE_ID`、15 张视图基表或 `speed_billing` 写库调优**必读 `.agents/rules/db-migrations.md`；触及 `model/{pricing,model_pricing}*.go`, `balance_ledger*`, `speed_billing_*` 或结算必读 `.agents/rules/billing.md`。

## 一、PostgreSQL 18.6 验证范围与跨库兼容

生产基线 **PostgreSQL 18.6**，升级候选在隔离环境验 **18.7** 对比 **18.6**；**严禁连生产库测试**。
- **实测收敛与兼容**：免跑 SQLite/MySQL/旧 PG 实测矩阵，仅跑受影响契约回归与编译/类型检查 (无残余风险免扫全仓或大范围 `-race`)；**代码须保三库兼容与回归用例** (SQLite / MySQL >=5.7.8 / PG >=9.6，`LOG_SQL_DSN` +ClickHouse，禁无降级单方言代码)。
- **驱动与 DDL**：GORM 核心与驱动属配套集，升级前核兼容并隔离实库验证，记录版本、命令与结果；DDL 必遵 `.agents/rules/db-migrations.md`。

## 二、GORM 与跨方言 SQL 规范

- **GORM 优先**：用 `Create`/`Find`/`Where`/`Updates` 并由 GORM 托管主键，禁手写 `AUTO_INCREMENT`/`SERIAL`。
- **行锁必用 `lockForUpdate(tx)`**：`SELECT ... FOR UPDATE` **必调** `lockForUpdate(tx)` (MySQL/PG 加锁，SQLite 跳过)；**严禁用** GORM v1 `tx.Set("gorm:query_option", "FOR UPDATE")` (v2 静默忽略未加锁！) 或散写 `clause.Locking{Strength: "UPDATE"}`。特殊锁语义 (如 MySQL 间隙锁) 须置于显式方言分支并提供全库回退。
- **裸 SQL 方言**：用 `common/database.go` 的 `common.UsingMainDatabase` / `UsingLogDatabase` (替旧 `UsingPostgreSQL`/`UsingMySQL`/`UsingSQLite`)；列名 PG `"col"`、MySQL/SQLite `` `col` ``，保留字用 `model/main.go` `commonGroupCol`/`commonKeyCol`；布尔用 `commonTrueVal`/`commonFalseVal`；JSON 留 `TEXT` 回退；SQLite 加列用 `ALTER TABLE ... ADD COLUMN` (禁 `ALTER COLUMN`)。
- **禁布尔默认 Tag**：代码已维护默认值时免写 `gorm:"default:true"` (MySQL/PG 差异致重启 `AutoMigrate` 反复 `ALTER TABLE`；未经三库实测禁改 `default:1`)，改在归一化/Hook/服务层赋值。

## 三、批量刷盘与 Redis / 内存缓存陷阱

1. **主键排序刷盘**：高频统计 (`token_routing_metrics`) 有界内存聚合、按秒分批并**按主键排序**写库防 PG 死锁；单行约束错丢坏行记日志不堵后续；DB 瞬断留增量重试。`speed_billing` 写库调优必遵 `.agents/rules/db-migrations.md` 与 `.agents/rules/billing.md`。
2. **缓存与接口陷阱**：直改 SQL 用户角色/权限后删 Redis `auth:user:version` 与 `permission:user:revision`；直写库改渠道/模型配 `abilities` 并注意 `NODE_TYPE=slave` ~1m 缓存延迟；专属分组三步授权 (入 `GroupRatio` -> `PATCH /api/option/group-catalog` 全目录+`revision` 标 `exclusive` -> `PUT /api/option/group-entitlements/<uid>`，直调 `PUT /api/option/` 报 `invalid public model lines`)；`PUT /api/channel/` 仅传变更字段，改 type 60/61 后回读插件绑定 (防 `invalid api platform: 60`)。

## 四、本机测试容器与 `TEST_*_DSN`

DB/缓存单测缺 DSN 静默 `SKIP`。在 `127.0.0.1` 随机端口起容器 (禁连远端/共享库)，测毕 `docker rm -f`：
```bash
rg -n 'POSTGRES.*DSN|_TEST_DSN|TEST_POSTGRES|TEST_.*REDIS' <affected_dirs> -g '*_test.go'
# 常见：TEST_POSTGRES_DSN, TEST_POSTGRES_{LOG,ADMIN}_DSN, TEST_{AGENT,PARTNER}_MIGRATION_POSTGRES{,_18_6}_DSN,
# TEST_{IM21_GATE,PROCESS_ROLE,RESPONSES_WS,WALLET}_POSTGRES_DSN, TEST_REDIS_ADDR, TEST_AUTH_REDIS_DSN
pg_pw="$(openssl rand -hex 16)"
docker run -d --rm --name "newapi-test-pg186-$$" -p 127.0.0.1::5432 \
  -e POSTGRES_USER=newapi_test -e POSTGRES_PASSWORD="${pg_pw}" -e POSTGRES_DB=newapi_test postgres:18.6
docker run -d --rm --name "newapi-test-redis8-$$" -p 127.0.0.1::6379 redis:8
go test -v -count=1 <pkgs> > "$test_log" 2>&1 && grep -c SKIP "$test_log"
~/.agents/skills/newapi-feature-delivery/scripts/baseline-diff.sh origin/main <pkgs>
```
