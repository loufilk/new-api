# relay/AGENTS.md — 中转协议、过载保护与流式热路径规范

> **范围**：触及 `relay/`, `controller/`, `dto/`, `modules/imagegen/`, `common/body_storage.go`, `relaykit/`, `tokenkit/` 或 SSE/WS、Body 缓存与过载热路径，必遵本文件与根 `AGENTS.md` (JS 插件见 `plugins/tasks/AGENTS.md`；刷盘见 `model/AGENTS.md`)。计费、`Usage` 或图片张数必读 `.agents/rules/billing.md` (`pkg/billingexpr/expr.md`)。

## 一、中转协议、零值语义与流式 / WebSocket

- **`StreamOptions`**：新渠道支持 `StreamOptions` 时须加入 `streamSupportedChannels`。
- **可选标量 DTO 指针 + `omitempty`**：解析并重序列化发上游的 DTO 中，可选标量必用指针 (`*int`/`*uint`/`*float64`/`*bool`) + `omitempty`：未传 `nil` 省略；显式 `0`/`0.0`/`false` 或 Codex Responses `store: true`、`previous_response_id` 保非 `nil` 透传。**禁**非指针标量 + `omitempty` 吞零值或覆盖持久化开关。
- **流式交付计费**：对话流仅在帧实际送达后计入输出；断流保留已观测真实值，**禁**对未送达帧推算扣费。
- **Responses WS 握手前准入**：`GET /v1/responses` 升级 WS 时，**返 `101` 前**必验用户可用分组有启用且支持 WS 的渠道 (`ChannelSupportsResponsesWebSocket`/`HasResponsesWebSocketChannel`)；无则直返 **`426 Upgrade Required`** 供 Codex CLI 回退 HTTPS SSE，**禁先 `101` 再发 WS `503`**，禁在不支持 WS 的上游误开 `responses_websocket_enabled`。
- **异步生图边界**：`/v1/images/tasks` 归 `modules/imagegen/`，禁回流 `controller/image_async.go`, `service/image_async.go`, `router/relay-router.go`。

## 二、高并发、过载保护与热路径

1. **准入先于读 Body**：并发限制与欠费拒绝 (arrears guard) **必在认证后、任何逻辑 (含 `TokenAuth` 拦截器) 读 Body 前完成**。高频欠费回查限频，允许拒绝跨查询失败短时维持 (**必设最大 TTL** 防永久误拒)。准入拒绝 (`401`/`403`/`408`/`413`/`429`/`503`) 必保 **0 上游请求、0 预扣、0 结算写库**。
2. **有界 Body 与磁盘溢写 (`common/body_storage.go`)**：写临时盘前 (含整包与缓存文件) **必原子预留磁盘配额**；文件缺失、读失败或清理时**对称释放配额** (禁泄漏或死循环重试)。磁盘耗尽或 I/O 失败快速拒绝，**禁无预算回退大块堆分配**；性能哨兵同测容器 RSS 与 Go 堆压力 (`GOMEMLIMIT`)。
3. **上传超时与长流解耦**：解压缩层前用 `http.ResponseController.SetReadDeadline` 限上传空闲与总时长 (含 `gzip`/Brotli/Zstd 与 chunked)；**Body 读完必立即清除 ReadDeadline**，防长时 SSE 流被误断。
4. **大请求早释放**：获上游响应 (或流结束) 且过重试窗口、无 attempt 插件依赖原始 Body 时，立即释放大解码结构体与原始 Body 缓冲，仅留轻量元数据 (reasoning / web search 开关)。
5. **渠道编辑陷阱 (`PUT /api/channel/`)**：仅传变更最小字段 (`{id, models}` 或 `{id, setting}`，多传 `status` 报参数错)；改 type 60/61 后**必回读确认插件绑定未丢** (空则报 `invalid api platform: 60`)。

## 三、上游用量、图片计费与任务插件门禁

- **计费与图片张数 (必读 `.agents/rules/billing.md`)**：触及 `RelayInfo` (`PriceData`/`TieredBillingSnapshot`/`BillingImageCount`/`UpdateImageCount`) 或乘数 (`dto.MaxImageN`, `relaycommon.MaxTaskDurationSeconds`, `maxTokensLimit`, `*uint`) 时，走 `common/quota_math.go` (`QuotaFromFloatChecked`/`QuotaRoundChecked`/`QuotaFromDecimalChecked`/`WalletQuotaFromDecimalStrict`) + `attachQuotaSaturation` (`other.admin_info.quota_saturation`) 与 `PriceData.AddOtherRatio`；图片按非空 `url`/`b64_json` (`openaiImageResponseCount`) 经 `UpdateImageCount`/`image_count` 计，禁按 `data.#`/`len(data)`，SSE 仅 `done`/`eof` 下调。
- **JS 任务插件与路由契约**：改审 `plugins/tasks/`, `ops/task-plugins/`, `pkg/jsplugin/` 必读 `plugins/tasks/AGENTS.md` 与 `docs/plugin-api/v1.md`；改后台/边缘路由跑 `(cd ops/server && python3 -m unittest tests/test_dashboard_route_contract.py)`。
