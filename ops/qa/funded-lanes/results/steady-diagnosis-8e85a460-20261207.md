# 8e85a460：完整持续压测未通过的定位记录

候选：`8e85a4603945a744d65e5b25a693224cabf39bd2`。四个二进制均来自同一干净提交；gateway SHA-256 为 `15a0708817f53fc0efb66154b7f765000bcccaf8a1d2e0f879be025006a12a9d`。

## 原始结果

3,000 RPM 热账号、60 RPM 普通账号，完整 1,800 秒到达窗口，64 个真实拨款 grant，上游固定两秒 headers 延迟，10% 热请求为完整 120 秒 SSE。全部 91,800 个计划请求首次成功，无重试、漏发或补发。90,000 个 lane owner 和 1,800 个 ordinary owner、1,285,200 quota、64 个 grant 关闭归还及 91,800 个 PostgreSQL/ClickHouse 原 ID 全部对账通过。

**正式结果为失败。** 原 `acceptance.json` 和已提交的 `steady-8e85a460-20261207.json` 保持不变；全局 P95 和最终对账成功不能抵消以下窗口及队列门槛失败。

| 失败项 | 实测 | 固定门槛 |
| --- | ---: | ---: |
| 热短请求 `[420,440)` 完成数 | 872 / 900 | 至少 882 / 900 |
| 热短请求 `[1420,1440)` 完成数 | 877 / 900 | 至少 882 / 900 |
| 热 SSE `[540,560)` 完成数 | 97 / 100 | 至少 98 / 100 |
| 热短请求 `[740,760)` 首内容 P95 | 3,064.39 ms | 3,000 ms |
| 同窗热短请求逐 ID 首内容额外耗时 P95 | 1,042.91 ms | 1,000 ms |
| 普通账号 `[740,760)` 首内容 P95 | 2,557.85 ms | 2,500 ms |
| 普通账号 `[780,800)` 首内容 P95 | 2,562.76 ms | 2,500 ms |
| lane 日志队列最长 pending 时间 | 30.978970 s | 30 s |

普通账号两个失败窗口的逐 ID 首内容额外耗时分别为 536.51 / 541.83 ms，门槛 500 ms；对应终态额外耗时也超限。完整分布、全部窗口、原始失败列表见 JSON。

## 数据库阶段和运行条件

最慢 `[740,760)` 窗口中，热短请求的 reserve / socket-write fence / observe / settle P95 分别为 297.43 / 505.29 / 250.23 / 317.81 ms。按原 ID 把四段耗时相加后再求 P95，得到 909.87 ms；该数值没有把四个独立 P95 相加。

同期 request pool 增加 1,251 次等待、累计 143.836 秒，ordinary pool 增加 1,189 次等待、累计 4.755 秒，二者峰值均到 16 个连接。control pool 无等待。普通账号的微批收集队列 P95 仅 11.51 ms，结算段 P95 为 100.15 ms。资金请求没有重新出现每请求根钱包/Key 写锁，原先等待上游 headers 时长期占连接的问题也已解除；这里需要定位短事务变慢后造成的池排队。

本轮 fixture 的有效 `shared_buffers=128MB`、`max_wal_size=128MB`。PG 原始日志记录 55 次 checkpoint、18 条检查点过频警告，最短间隔 16 秒；每次 WAL 距离约 64 MiB，写阶段常达 20–44 秒。五个失败时间区间均与 checkpoint 写阶段重叠。日志还记录一次 lane 统计聚合 UPSERT 的 250 ms lock timeout，以及四次共享 `token_routing_metrics` UPSERT 因调用超时取消。原始 SQL、时钟和 checkpoint 区间保存在 `steady-postgres-correlation-8e85a460-20261207.json`。

这些记录证明当前测试配置存在频繁 checkpoint 和实际 SQL 等待。由于本轮未采完整 CPU/IO 指标，不能据重叠时间把全部尖峰归为单一原因。下一轮将显式使用 1 GiB WAL 预算，保持 fsync、full-page writes、同步提交、共享缓冲和连接上限，并记录有效配置、WAL/checkpoint/IO及资源变化。

早期进度读取器曾周期性完整解析已有原始文件，在 t≈840 秒换成持续增量读取。部分失败窗口与旧读取器运行重叠；t=1420 的失败发生在替换之后，旧读取器不能独立解释全部失败。后续正式到达期间仅运行轻量增量观察，编译和归档在负载外完成。

## 日志队列领取与写回预算

日志队列在 t≈783 / 793 秒的最老任务分别达到 30.978970 / 30.223561 秒，depth 为 166 / 120，parked 始终为零；t≈798 秒已回到 2.31 秒。两进程 control pool 同期无等待，ClickHouse delivery 同期年龄约 1–2 秒。

现有代码为一轮处理共用五秒 context：领取后设置 30 秒 lease，处理及最终 ACK/重试落库继续使用同一 context。轮末 context 失效时，已领取任务的结果写回也会失败，任务只能等待原 lease。这是明确的代码缺口；原日志只打印泛化 pending 信息，无法逐任务证明本轮六条错误的具体类别。

修复将停止领取新任务的预算与已确认 claim 的独立有界写回预算分开，保留原 request ID、attempt、next_retry_at 的 CAS。未知 claim COMMIT 或真实进程死亡仍遵守原自然租约；不改原记录、不缩 lease。新增分类错误和定向 PG 回归用于直接验证轮末取消、原 ID 重读与显示 ACK。

## ClickHouse 故障身份采样

旧 ClickHouse 的初始 `cmdline_sha256` 为 `e3b0c442…`，即空字节摘要；重启进程摘要精确匹配冻结配置中 226 字节的真实 argv。旧采集器只在刚 spawn 后读取一次命令行，ready 后虽再核 PID/start ticks/exe，却未保存新的命令行观察。严格离线检查因此拒绝该项。

原进程 PID 708 实际以 SIGKILL / −9 退出；重启 PID 1227 的 start ticks 递增，exe 与二进制 SHA 相同，配置 SHA 相同。实际停机 10.0118 秒，期间连接被拒绝；原有 29,853 行重启后仍存在。两笔原失败投递均保持原 payload，generation 从 1 增至 2，在原 lease/retry 到期后收到 ACK。

修复后的采集器保留初始样本，额外保存真实 spawn argv 摘要、ready 后非空且严格匹配的身份，以及发信号前的实际身份。旧失败结果不补写、不重标。新候选必须重新执行故障并满足完整证据链。

## 证据

- 完整验收：`steady-8e85a460-20261207.json`。
- 逐 ID 性能定位：`steady-performance-diagnosis-8e85a460-20261207.json`。
- PG 原始时钟及日志定位：`steady-postgres-correlation-8e85a460-20261207.json`。
- 原始证据归档：`newapi-concurrency-evidence-8e85a460-20261207.tar.gz`，671 个文件，120,097,667 字节，SHA-256 `aa1ff07caee5adabe96f15df4c99bd9d3a2bddbcd00543f0e20d04c3cec114a2`。
