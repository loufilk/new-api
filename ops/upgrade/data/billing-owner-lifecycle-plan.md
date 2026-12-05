# 账务热队列与历史凭证分离提案（未实施）

只读源码基线：`29bd94b09f5a93a8dd4a37c35be0ef4ca774ea30`。本文不附可执行迁移，不修改系统配置或保留期限；未连接数据库、未运行测试。先缩小恢复队列扫描范围，保留原账务 owner，最后再判断是否需要物理分离。它不解决同一钱包的行锁，也不保证任何吞吐收益。

## 现有保护与缺口

`model/billing_finalization.go` 的 `BillingFinalization.RequestID` 是全局主键。`claimBillingFinalizationTx` 和 `ReserveBillingFinalization` 分别使用原 ID 冲突后加锁读取同一 owner。`ProbeBillingFinalization` 也从这个唯一入口等待未知提交，而不是把暂时看不到的记录当作可以重新扣费。正常结算、退款和任务交接会核对原用户、资金来源、Key 身份、保留额度或原任务凭证；用途不同，不能以一个「已见过」标志统一替代重放结果。

| 读路径 | 当前筛选和排序 | 已有索引（源码定义，非现场目录） |
| --- | --- | --- |
| `GetReadyBillingRefunds` | `refund_ready_v2`、到期（包括 `next_retry_at=0` 的首轮），按 `next_retry_at, request_id` | `idx_billing_refund_due(state, next_retry_at, request_id)` |
| `GetReadyBillingSettlements` | `settlement_review_v2`、存在原始恢复证据、正数到期时间、次数未耗尽，按 `next_retry_at, request_id` | 同用 `idx_billing_refund_due`，额外条件为过滤项；真正认领仍重查并锁原 owner |
| `GetReadyBillingSettlementLogs` | `settled`、存在原始恢复证据、正数到期时间，按 `settlement_log_retry_at, request_id` | `idx_billing_settlement_log_due(state, settlement_log_retry_at, request_id)`；仅修既有日志，不重新结算 |

索引覆盖了队列的时间顺序，但当前键被整个表维护。另有 `idx_billing_refund_queue(state, updated_at)`，不等于上述 due seek；不因本次三条待办查询而推断它可删。`ReadFinancialReviewReport` 是只读巡检，按 `request_id` offset 扫描全量并在代码里分类。空问题页不代表已扫完；不能把该查询或它的结果用作已结算、可迁移或可删的证明。

已有 [`pg-preflight.sql`](pg-preflight.sql) 查大表、死元组、索引与锁；先复用它，不造第二份全表扫描工具。已有 [影子投影和对账](README.md) 只覆盖启用后明确发出的统计事件，其全局投影 guard 与财务 owner 分责。缺投影事件不代表没有消费，已投影也不代表可以移除 owner。读路径拆分不能改用 Redis/ClickHouse 判断是否可动账。

## 第一阶段：先做加法，分离热索引而不搬记录

1. 在隔离 PG 18.6 上以合成数据复现旧表占绝大多数、各队列稀疏、积压突增和持续写入四种条件。先比真实应用 SQL 的查询计划、读块和检查行数，保留原索引作同机对照。记录表级 autovacuum 配置、索引大小、长事务/旧快照、WAL 和副本积压。查询未占显著成本时，不上新索引或新队列。
2. 若门槛成立，只选最慢路径做同排序的窄部分索引：结算恢复可用 `next_retry_at, request_id` 加固定 `settlement_review_v2`、非空证据、`next_retry_at > 0`；日志修正可用 `settlement_log_retry_at, request_id` 加固定 `settled`、非空证据、正数时间；若退款才是瓶颈，其谓词只按 `refund_ready_v2`，不能排除零时间。`<= as_of` 保留在查询中，不把当前时间放入索引谓词；新索引不包含恢复快照文本。优先不改认领的状态、租约、次数和锁顺序。
3. 当前 ORM 把状态作为参数。通用预备计划不能证明 `state = $1` 等于部分索引的固定状态；提交前必须用实际 Go/PG 驱动核验通用和定制计划。必要时只在对应内部查询中增加等价的固定字面谓词，时间继续传参，不接受客户端状态作为 SQL；不要通过全局关闭预备计划来证明优化。[PostgreSQL 部分索引](https://www.postgresql.org/docs/18/indexes-partial.html)。
4. 如获批实施，分离显式迁移与启动 `AutoMigrate`；核对目标 schema/表 OID、索引定义与谓词、空余磁盘、WAL 和维护预算。只在事务块外、逐个进行并发索引创建。并发建索引仍有两次扫描和等待；监测旧快照、索引进度、I/O、网关 P95/P99、WAL/副本滞后以及队列最老等待。如超预批预算则中止，不无限重试。核对 `pg_index` 的 `indisready`、`indisvalid` 和精确定义；同名并不证明可用。失败可能留下无效但增加写开销的索引，仅清理经确认是本次新增的失败对象。[PostgreSQL 并发建索引](https://www.postgresql.org/docs/18/sql-createindex.html#SQL-CREATEINDEX-CONCURRENTLY)。
5. 先用新索引跑旧镜像、再跑候选，保留旧索引和全量表。旧读路径、认领和 `ON CONFLICT(request_id)` 不变，应用回退不需逆向迁移；如写放大不可接受，另开维护操作事务块外并发移除**本轮新增**非约束索引。对 autovacuum 先查有效表级阈值与阻塞，再另外评估有预算的表级调优，记录原值与回退方式，不做表重写或 `VACUUM FULL`。[PostgreSQL 例行维护](https://www.postgresql.org/docs/18/routine-vacuuming.html)。

## 只有证明确实需要时：影子热队列与冷凭证

- 热表只作为可重建的任务索引，记录原 `request_id`、待办种类、到期时间和用于识别过期调度的版本。候选写路径与原 owner 的状态变更处在同一 PostgreSQL 事务；不允许两个有独立动账权的 worker。worker 按 due/ID 有界查询，认领仍锁原 owner 并重验状态、证据和版本。热表缺行、坏行、worker 失联均不得据此释放、重发或补扣；启用原扫描或按原 owner 重建。新旧实例混跑时只影子比较，不接管，除非已证明所有写入口都能维持该契约。
- 冷表目前只允许**复制**，即使退休也保留原数据与原主键。可提名的仅为已核实的 `settled`/`refunded`，并须在一致快照与原 owner 锁边界核对对应的资金、Key、订阅（适用时）和不可变终态证明。没有未明提交、纠错、待投影、审核、投诉留存或异步依赖；年龄只是先筛选条件，不是终态证据。遇到 `held_v2`、未知送达、`settlement_review_v2`（包括不再自动重试）、`refund_ready_v2`、`refund_review_v2`、遗留 `refund_pending`、`task_owned` 或无法识别/对账记录，不可当作可退出热路径的终态。`task_owned` 关闭的是 relay 入口，不是任务后续扣费、退款或恢复。
- 将来另行获批物理分离时，必须保留一个非 TTL 的全局 original-ID guard：按现有 `request_id` 等值语义，用 PostgreSQL 主键作**所有**请求和所有钱包/订阅/任务写入口的先占约束，与创建/终态写在同一事务。guard 至少可取得原用户、资金、Key 身份及代次（存在时）、预留与来源拆分、订阅/任务绑定、不可变报价与终态金额（存在时）及权威明细指针；旧记录缺字段须明确遗留状态，不猜测/补零。保留核验同一请求原结果与拒绝异身份/异金额的能力，不用独立日期分区、Bloom filter/Redis TTL、每节点本地 ID 集或 ClickHouse 替代。明细缺失、哈希或身份冲突则原 ID 仍禁止新占，交原负责流程恢复。按日分区仅适合不掌握动账权的历史明细；分区表的声称全局唯一约束必须包含分区键，`(day, request_id)` 不能跨天挡住相同 ID。[PostgreSQL 分区限制](https://www.postgresql.org/docs/18/ddl-partitioning.html#DDL-PARTITIONING-DECLARATIVE-LIMITATIONS)。
- 影子导出按原主键进行可续跑小批复制，写路径追加可比较事务变更；只用水位不能发现旧 ID 的状态更新。用同一快照逐 ID 核对完整覆盖、冲突和金钱不变量，异常停止。回退时先排空新 worker、切回原扫描，保留影子数据供对账；不回档数据库或撤销升级后合法写入。只要回退目标仍直接查询/写旧 `billing_finalizations`，旧记录就始终留在原表，原 owner 不可换成跨库联查或可过期墓碑。物理移除、历史删除、分区 detach/drop、自动回收与 TTL 均不在此轮范围。

## 验收门槛（尚未执行）

- 旧、新镜像同库模拟；PG fresh/历史升级与重启可重复；隔离中断并发建索引、留下无效索引、恢复、切回原查询。依据相同时间点和限制，比较三条队列按 ID 的排序与完备性，包括首轮退款、相同 due、历史缺证据、到期前后、确认失败和人工待核。
- 逐原 ID 对账：热条目缺失/重复、owner 同 ID 竞争、原请求重放（含跨日期）、改金额或 Key/来源/代次重放、未知 COMMIT、任务长尾、日志失败、取消以及切换期间活跃写入。不得新增扣款/退款/外部派发，原三钱包、Key、订阅及未解决资金总量不漂移；现有可恢复负债必须仍可找到。
- 同机同版本、相同负载，分别比较队列查询 p95/p99/扫描行、锁/连接等待、资源和 WAL，以及正常与同热账户的首字延迟。单个索引只在结果一致并观测到收益、写成本未超预算时采纳；否则保留原查询和表。本文不代表已完成任何性能、迁移或生产验收。
