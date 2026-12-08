# Canvas Studio / NewAPI 真实协议联调

状态：通过。49 项检查通过，0 失败；supervisor 记录退出码 0。本轮耗时 1.632 秒。

## 被测链路

NewAPI im.23 与 Canvas Studio 原版 `f45b663b691dec819b32b8b990b51386fac42f18` 均为实际构建运行服务；PostgreSQL 18.6 和 Redis 为隔离本地实例。只有模型供应商响应由本地 fixture 提供。

HTTP 登录、浏览器会话授权、服务端交换、Canvas 身份和加密 Key 存储、模型列表、JSON/SSE relay、主站管理 API、PG 结算均实际执行。driver 在单一 supervisor 的网络命名空间运行，使用 localhost 的浏览器 Secure cookie 兼容规则。

主站构建 SHA-256：`fa6776085f518144f048c763ece2b28bc177a8945f586aec77f79470068d3aaa`。

协议脚本 SHA-256：`8e5824201ff2a87b1843e1d9caddf5b7e1b56d443bdac001046c3c39c8cc02d4`。

## 同账户钱包核对

主站用户 ID 与 Canvas 用户 ID 均为 **88102**；专用令牌 ID 为 **1**。初次关联、重复关联、恢复后关联都使用此令牌。

| 请求 | 主站 request_id | 钱包扣费 quota | 唯一结算收据 | 消费日志 |
|---|---|---:|---:|---:|
| chat_json | `202612080313510760932288268d9d6pVa2AOgO` | 80 | 1 | 1 |
| image_json | `202612080313513815661198268d9d6JiA5pFyu` | 5000 | 1 | 1 |
| chat_sse | `202612080313516794013488268d9d62BqL0kee` | 80 | 1 | 1 |
| image_sse | `202612080313519803532068268d9d6oM7KmQph` | 5000 | 1 | 1 |

每笔同时核对 user_id、token_id、channel_id、model_name、request_id、quota；主站钱包、paid 钱包、用户已用额度和令牌已用额度的变动完全相同。每笔 request_count 增加 1；普通用户控制台 API 返回的钱包与消费日志也一致。

聊天 fixture 为 128 输入 tokens、16 输出 tokens，表达式 `tier("qa", p*1 + c*2)`，每笔 `(128 + 16×2) / 1000000 × 500000 = 80 quota`。图片 fixture 为 1 张图，表达式 `tier("qa", fixed(0.01)) * image_count`，每笔 `0.01 × 500000 = 5000 quota`。

本轮 4 笔合计 **10160 quota / $0.02032**。钱包从 **499999920** 减少到 **499989760**。初始 used_quota 已有首轮成功聊天的 80 quota；因此本轮后用户 used_quota 为 10240，总 request_count 为 5。

## 拒绝与恢复检查

- 未列入白名单的授权回调、exchange 回调不匹配均返回 400。
- state 不匹配返回 400，原有效 state 后续仍可完成关联。
- 授权码再次 exchange 返回 400。
- 浏览器携带其他用户 ID 返回 409 STUDIO_USER_MISMATCH。
- 主站真实令牌管理 API 禁用 Key 后，Canvas relay/session 返回 STUDIO_RELINK_REQUIRED；重新关联返回 409，未创建替代 Key。
- 通过主站 API 恢复 Key 后重新关联成功，仍为原令牌 ID；失败请求没有扣费。

## 首轮发现与修复

首轮结果保存于相邻 `canvas-flow-1796699572593596800/summary.json`：25 项通过，图片请求因 QA seed 的固定价格表达式括号位置错误返回 400。旧值为 `tier("qa", fixed(0.01) * image_count)`。修正 QA fixture 源码，并通过真实 root `GET/PATCH /api/option/model_pricing`、携带 expected_version，将当前隔离数据库改为合法表达式后完成本轮回归。

## 重现

先由 `run-local.py --resume-latest --with-canvas` 启动已准备的隔离实例，再向所属 state 目录的 `control.json` 写入 `{"action":"canvas-flow"}`。supervisor 执行：

```text
python ops/qa/speed-canvas-integration/canvas-flow.py --state-dir <owned-local-state> --output-dir <new-QA-results-directory>
```

该脚本拒绝非 localhost 固定服务和未标记为本项目所有的实例，拒绝覆盖已有 summary。`summary.json` 保存脱敏检查、逐笔请求、钱包前后值、PG 收据与主站日志字段；凭据和授权码不进入结果文件。
