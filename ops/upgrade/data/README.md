# NewAPI 数据线验收

## 用户用量统计缓存

只缓存 `GET /api/log/self/stat` 展示数据，不缓存鉴权、价格或余额。每请求重新校验登录身份和时间范围；筛选、用户、权限、数据库相互隔离。历史合计 TTL 5 秒、独立近一分钟 RPM/TPM TTL 1 秒。2048 个条目、32 个构建、每构建最多 128 个保留等待者，单段等待/构建上限 15 秒。本节点成功写日志、更正或留存删除后失效，其他节点依 TTL 刷新。

`pg-preflight.sql` 只读观察索引、死元组、表级参数、连接等待与锁数量。不自动调 autovacuum 或 DDL。规模、繁忙时段和实际执行计划决定是否另排维护。

## 影子统计（默认关闭）

每次原有同步/恢复结算已加上可选 PG 事务内事件出口。只有 `BILLING_SHADOW_PROJECTION_ENABLED=true` 才写。事件只记原 request ID、账户、Key 数字 ID、资金来源、权威 quota、时间、版本和完整性哈希，不存 Key 密钥、内容或猜测的用量。不修改结算公式，也不替代现有报表。

**本轮不在生产开启。** 缺表、权限或 PG 写容量时，开启会使该次结算事务回滚；原冻结与已持久化结算意图保持待恢复。原有实例与任务拥有者等路径不发事件，混跑期间不可据此宣称完整。需另验启动就绪、真实业务/容量、权限、升级和回退后才可考虑打开。独立 worker 失败则不改变已提交账本。

管理员用授权的隔离库运行：

```sh
export SQL_DSN='postgres://<user>:<password>@127.0.0.1:<port>/<db>?sslmode=disable'
go build -o billing-projection ./cmd/billing-projection
./billing-projection -mode migrate
./billing-projection -mode migrate
./billing-projection -mode inspect
# 只对隔离网关开开关，正常结算产生事件后：
./billing-projection -mode once -batch 128
./billing-projection -mode worker -batch 128
psql "$SQL_DSN" -f ops/upgrade/data/reconcile-projection.sql
```

独立 worker 用两个以内的 PG 连接，批次上限 128。一事务提交应用 guard、UTC 15 分钟桶和确认。哈希不符或中断即不确认，重启重放；未确认事件不删，原 request ID 唯一键及 guard 不随月份归档。监控 pending、oldest_pending_age_seconds 及进程 exit；完整巡检扫描有成本，不高频执行。全局幂等依赖保留原财务 owner，另有影子事件防线；不要删除任何历史 owner 来腾空间。

回退只关闭事件开关、排空 worker、保留影子库表与账本。不回退已结算额度。对账由同一个 PG 只读快照完成；仅证明已发出的事件，不证明覆盖未接入路径。

尚未交付外部 ClickHouse 投影、历史回填/冷热归档、全协议统计、用户时区读接口、完整控制/数据面拆分。生成命令/tests 不证明生产压测或生产上线安全。

`test-data-layer.sh` 要求独立 PG 18.6 环境和干净提交；详细日志和哈希写到脚本输出的证据目录。不传生产 DSN，不用付费上游。

## 独立 ClickHouse 投递候选

本轮另有默认不启动的独立投递实现，见 [clickhouse-exporter.md](clickhouse-exporter.md)。
它不是正式已交付/验收功能，不改变上述影子开关、余额、源事件或原 PG 投影。
新代码和回归仅已编写，尚未编译或运行；必须按最终同提交完成隔离验收。
