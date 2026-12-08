# Canvas 真实 UI 两次请求账务核对

**结果：85 项只读核对全部通过，0 差异。** 实际浏览器完成一次 `gpt-qa-chat` 文本生成和一次 `gpt-image-1` 图片生成；两个请求均由普通用户 `88102`、既有 Canvas 专用 Key `1` 计费。新增消费为 **5,080 quota，即 $0.01016**。用户请求数从 7 增至 9，累计 used quota 从 15,320 增至 20,400，对应主站概览显示的历史消费 **$0.0408**。

该轮为同源浏览器集成测试：主站和原版 Canvas 均使用 Sites 实际返回的 `http://127.0.0.1:4173/`，后台仍为真实 NewAPI 与 Canvas 服务。模型上游使用本地固定响应 fixture，登录、授权、Key 复用、请求中转、消费收据和钱包账务均由原应用处理。原双端口 49 项协议验证单独保留。

## 快照与可复核范围

| 快照 | 北京时间（UTC+8） | 原始日志时间 |
| --- | --- | --- |
| UI 请求前 baseline | 2026-12-08 12:07:13.806032 | `2026-12-08T04:07:13.806032Z` |
| UI 请求后 after | 2026-12-08 12:16:49.495883 | `2026-12-08T04:16:49.495883Z` |

两个快照来自 PostgreSQL 18.6、隔离数据库 `speed_canvas_ui`，由 supervisor 的固定 control action 执行 `REPEATABLE READ READ ONLY` 事务。baseline 已固定保存，after 根据新增主键和 request ID 比较。检查覆盖六个合成账户、全部现有 Key、订阅用量、速度计费收据、消费日志、钱包流水与账务操作。

证据目录为 `20261208T040541Z-qlp4ghy9/`：

- `ui-billing-baseline-1796702833741587914/snapshot.json`：请求前白名单金融字段快照。
- `ui-billing-after-1796703409422530032/snapshot.json`：请求后同一字段集合。
- `ui-billing-after-1796703409422530032/summary.json`：85 项检查、差异列表和精确增量；`status=passed`、`balance_delta_measured=true`、`differences=[]`。

driver SHA256 为 `d34000212d4559f965b04fa6d03c3939271a844270d2a857490cddec4bb04d2f`；固定 SQL SHA256 为 `960bfbb0da83248588f873d6e31109ebb6a51be31255b0ef2b38a889b037ba87`。快照未读取 API Key 内容、会话令牌、密码、收据 payload 或原始日志文本。

## 两个实际请求

| 项目 | 文本生成 | 图片生成 |
| --- | --- | --- |
| 模型 | `gpt-qa-chat` | `gpt-image-1` |
| request ID | `202612080410287734077598268d9d6XljpXrDs` | `202612080411065891130818268d9d6ioUCxLCF` |
| 收据 event ID | `speed:settle:202612080410287734077598268d9d6XljpXrDs` | `speed:settle:202612080411065891130818268d9d6ioUCxLCF` |
| 用户 / Key / 渠道 | `88102 / 1 / 88201` | `88102 / 1 / 88201` |
| 消费日志 ID | `17` | `18` |
| 钱包流水 / 账务操作 ID | `8 / 8` | `9 / 9` |
| 流式标记 | `true` | `false` |
| 计费 quota | `80` | `5000` |
| 账户及扣减 | `paid / -80` | `paid / -5000` |
| paid 前后值 | `499984680 → 499984600` | `499984600 → 499979600` |
| funding source | `wallet` | `wallet` |
| adjustment | `false` | `false` |

每笔都匹配唯一基础收据和唯一消费日志；user、token、channel、model、quota、prompt/completion token 字段一致。每笔收据金额等于关联钱包流水扣减，流水属于存在的账务操作，operation 总额也与其明细一致。

## 用户钱包和 Key 前后值

| 字段 | baseline | after | 变化 |
| --- | ---: | ---: | ---: |
| 用户 `request_count` | 7 | 9 | +2 |
| 用户 `used_quota` | 15,320 | 20,400 | +5,080 |
| 钱包 `quota` | 499,984,680 | 499,979,600 | -5,080 |
| 钱包 `quota_paid` | 499,984,680 | 499,979,600 | -5,080 |
| 钱包 `quota_bonus` | 0 | 0 | 0 |
| 钱包 `quota_reward` | 0 | 0 | 0 |
| Canvas Key 1 `used_quota` | 10,240 | 15,320 | +5,080 |
| Canvas Key 1 `remain_quota` | -10,240 | -15,320 | -5,080 |
| 订阅 1 `amount_used` | 500,000 | 500,000 | 0 |

Key 1 在两个快照中均属于用户 `88102`，`status=1`、`unlimited_quota=true`、`deleted_at=null`；上表 remain quota 为该无限额度 Key 的记账字段。全部 Key ID 在前后均为 `[1, 88301, 88302, 88303]`，没有新增 Key。其他三个 Key 的 used/remain quota 变化为 0；其他五个合成账户的钱包、使用量和请求数变化均为 0。订阅仍为同一 `quota_period=1`，本轮两笔均从 paid 钱包扣费。

after 新增恰好 **2 张收据、2 条消费日志、2 条钱包流水和 2 个账务操作**。baseline 中已有的收据、消费日志、流水和操作未改变。计价换算使用本测试部署的 `500000 quota = $1`。

## 返回控制台与构建来源

浏览器主流程实际点击 Canvas 返回控制台，主站精确 `/console` HTTP 兼容入口成功转到 `/dashboard/overview`；主站概览显示 9 次请求和 $0.0408 历史消费，与上述 PostgreSQL 快照一致。Go `/console` 与原静态安全 fallback 的回归另有 2 个顶层测试、59 个 t.Run 用例通过，见 `../console-redirect/`。

本次运行的 new-api 二进制 SHA256 为 `bea55a91d465a2ec8f4027cd97a87be7ba77528d2960e3d6c419e2742c80e5af`，嵌入前端 index SHA256 为 `4ff8b8cd26c386128038fd802e05ec608dbe268b3d438391520c8b9293a26a41`。运行摘要记录 `44b4bb5a` 与当时工作区修复，包含 `/console`、About 和七语言 mdash 修复；Canvas 使用固定原版 `f45b663b691dec819b32b8b990b51386fac42f18`。
