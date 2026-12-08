# 128k 速度计费定向验收

2026-12-08 在当前 `im.23` 工作区执行：源码提交 `44b4bb5a4f68db725417e0b3b60005f2e30d7ea3`，tree `d3dc33b9ac61ed90881e95cf76e9e3ca441c0599`，另含本次新增的 Redis 准入容量测试。确切工作区补丁和逐文件 SHA256 保存在 [attempt-2/source.patch](attempt-2/source.patch) 与 [attempt-2/tested-source-sha256.json](attempt-2/tested-source-sha256.json)。

## 结果

| 范围 | 顶层测试 | 末级用例 | 结果 |
| --- | ---: | ---: | --- |
| 默认配置与非法恢复参数 | 1 | 5 | 通过 |
| 输出估价与上游请求上限 | 1 | 11 | 通过 |
| 会话、订阅、实时重试、任务补差及退款 | 7 | 8 | 通过 |
| 批量结算、Redis 准入/恢复、统计与启动表结构 | 13 | 16 | 通过 |
| 合计 | **22** | **40** | **0 失败、0 跳过** |

Go JSON 中父项与子项合计为 45 个通过标记。完整执行及清理耗时 143.99 秒；[summary.json](attempt-2/summary.json) 和四份 JSONL 保留每个测试名、退出码与结果。

使用独立 PostgreSQL 18.6（56661）与 Redis 8.8.0（56662），未共用浏览器验收数据库。PostgreSQL 的 `fsync`、`synchronous_commit`、`full_page_writes` 均开启。Go 1.27.4，`GOMAXPROCS=1`、`GOGC=30`、`GOMEMLIMIT=512MiB`、`go -p 1`，每组测试 `-count=1`。结束时两个依赖均正常停止，见 summary 的 cleanup 和停止日志。

## 128k 准入事实

`TestSpeedBillingRedisOutputEstimateAdmissionCapacity` 使用真实 PG 账户与 Redis 冻结，在固定钱包/Key 预算 131072、每输出 token 计 1 quota、只考虑输出费用的条件下，得到以下结果：

| 输出估价 | 可同时接受的冻结数 | 下一次申请 | 冻结合计 |
| --- | ---: | --- | ---: |
| 历史配置 4096 | 32 | 拒绝 | 131072 |
| 当前默认 131072 | 1 | 拒绝 | 131072 |
| 明确较低请求上限 32768 | 4 | 拒绝 | 131072 |

测试还断言：拒绝的申请不会增加冻结；准入冻结不会预扣 PG 钱包，也不增加已用额度。131072 / 4096 = 32，因此同一输出单价下，默认值的**输出部分冻结金额为旧值的 32 倍**。真实请求还受输入费用、定价表达式、固定收费和账户余额影响；最终账单沿用实际用量结算。

`TestSpeedOutputEstimateDoesNotChangeProviderCap` 覆盖 Chat、Responses、Claude、Gemini、零值兼容和图片请求。它在估价调用前后序列化原 DTO 并比较，确认实际发送上游的 `max_tokens` / `max_output_tokens` 等字段保持原请求语义；有较低明确上限时使用较低值，没有上限时默认估价 131072，显式将全局估价设为 4096 时也不改写请求上限。

## 结算与启动覆盖

实际 PG/Redis 用例覆盖会话不建立逐请求 PG 预扣、订阅选择、实时重试已观察用量只结一次、任务原资金来源与周期、终态竞争和标记重试、Midjourney 终态胜者退款、微批提交与重复事件、事务回滚、原账户退款、过期/撤销赠金、负余额充值、strict 切换、Redis 未确认事件回收/排空、统计投影及保留边界。

启动相关用例通过只读事务执行 `CheckSpeedBillingSchema`，并验证缺失映射列会被拒绝。当前本地 UI supervisor 另有真实新库迁移与恢复启动记录。完整分角色部署下的独立 DML 账户权限、新库/重复 migrator 的整套部署演练仍按部署验收执行，不能从这两个 schema 用例扩展推定。

本轮是正确性与准入容量回归，没有执行新的生产负载压测，也没有据此计算吞吐或延迟提升百分比。旧 4096 压测保持原配置与源码身份。

## 复现与历史尝试

在相同工具链目录布局下，选择未使用的 attempt 编号执行：

```bash
python ops/qa/speed-canvas-integration/run-speed-regressions.py --attempt 3
```

逐组原命令见 [attempt-2/commands.txt](attempt-2/commands.txt)。runner 创建自己的临时数据目录，PG 使用回环地址上的一次性 `qa` trust 账户，Redis 使用同一隔离实例的无密码回环连接；这些 DSN 不含凭据，依赖已停止。脚本拒绝覆盖已有 attempt，并保留依赖版本、源码、配置和清理证据。

[attempt-1/summary.json](attempt-1/summary.json) 记录当时为前端构建与浏览器验收协调资源而暂停；测试尚未开始、PG/Redis 尚未启动。正式完成记录为 attempt-2。
