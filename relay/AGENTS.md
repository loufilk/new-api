# relay/AGENTS.md — 中转协议、过载保护、流式热路径与任务插件规范

> **适用范围**：除 `relay/` 外，触及 `controller/`、`dto/`、`plugins/tasks/`、`ops/task-plugins/`、`pkg/jsplugin/`、`modules/imagegen/`、`common/body_storage.go`、`relaykit/`、`tokenkit/` 或中转、SSE / WS、Body 缓存与过载热路径，必遵本文件与根 `AGENTS.md`（`GOWORK=off` 与 `common/json.go`/`kitutil.*` 见根 `AGENTS.md`；指标刷盘与计费写库见 `model/AGENTS.md` §四）。计费或 `Usage`/图片张数必读 `.agents/rules/billing.md`（表达式同读 `pkg/billingexpr/expr.md`）。

## 一、中转协议、零值语义与流式 / WebSocket

- **`StreamOptions`**：新渠道若上游支持 `StreamOptions`，须将其类型加入 `streamSupportedChannels`。
- **可选标量 DTO 指针 + `omitempty`**：解析并重序列化发上游的 DTO 中，可选标量必用指针（`*int`/`*uint`/`*float64`/`*bool`）+ `omitempty`：未传 `nil` 省略；显式 `0`/`0.0`/`false` 或 Codex Responses `store: true`、`previous_response_id` 保非 `nil` 透传。**禁**非指针标量 + `omitempty` 吞零值或覆盖持久化开关。
- **流式交付计费**：对话流仅在帧实际送达后计入输出；断流保留已观测真实值，禁对未送达帧推算扣费。
- **Responses WS 握手前准入**：`GET /v1/responses` 升级 WS 时，**返 `101` 前**必验用户可用分组有启用且支持 WS 的渠道（`ChannelSupportsResponsesWebSocket`/`HasResponsesWebSocketChannel`）；无则直接返 **`426 Upgrade Required`** 供 Codex CLI 即时回退 HTTPS SSE，**禁先 `101` 再发 WS `503`**，禁在不支持 WS 的上游误开 `responses_websocket_enabled`。
- **异步生图边界**：`/v1/images/tasks` 归 `modules/imagegen/`，禁回流 `controller/image_async.go`、`service/image_async.go`、`router/relay-router.go`。

## 二、高并发、过载保护与热路径

1. **准入先于读 Body**：并发限制与欠费拒绝（arrears guard）**必在认证后、任何逻辑（含 `TokenAuth` 拦截器）读 Body 前完成**。高频欠费回查限频，允许拒绝跨查询失败短时维持（必设最大 TTL 防永久误拒）。准入拒绝（`401`/`403`/`408`/`413`/`429`/`503`）必保 **0 上游请求、0 预扣、0 结算写库**。
2. **有界 Body 与磁盘溢写（`common/body_storage.go`）**：写临时盘前（含整包写入与缓存文件）**必先原子预留磁盘配额**；文件缺失、读失败或清理时**对称释放配额**（禁泄漏或死循环重试）。磁盘耗尽或 I/O 失败快速拒绝，**禁无预算回退大块堆分配**；性能哨兵同测容器 RSS 与 Go 堆压力（`GOMEMLIMIT`）。
3. **上传超时与长流解耦**：解压缩层前用 `http.ResponseController.SetReadDeadline` 限上传空闲与总时长（含 `gzip`/Brotli/Zstd 与 chunked）；**Body 读完必须立即清除 ReadDeadline**，防长时 SSE 流被误断。
4. **大请求早释放**：获上游响应（或流结束）且过重试窗口、无 attempt 报告插件依赖原始 Body 时，立即释放大解码结构体与原始 Body 缓冲，仅留轻量元数据（reasoning / web search 开关等）。
5. **渠道编辑陷阱（`PUT /api/channel/`）**：仅传变更最小字段（`{id, models}` 或 `{id, setting}`，多传 `status` 报参数错）；改 type 60/61 渠道后**必回读确认任务插件绑定未丢**（空则报 `invalid api platform: 60`）。

## 三、JavaScript 任务插件（Task Plugin API v1）

- 改审 `plugins/tasks/`、`ops/task-plugins/`、`pkg/jsplugin/` 前**必读** `docs/plugin-api/v1.md`；改契约同步 `v1.schema.json` 与 `v1.d.ts`。
- **`description` 铁律**：`usageSchema` 与 `usageProfiles[].schema` 数值计费字段的 `description` 直接作后台**单价输入框标签**，**必须写「计费对象 + 单价」**（如 `image_count` 写 `Image generation unit price`/`图片生成单价`，禁写张数；`seconds` 写 `Video generation unit price`/`视频生成单价`），运行时仍返用量数量。单位放 `unit`，范围/默认值/结算放注释；文案简短、多语种等价、无价格数字、无句末标点，完工必人工复核。
- **禁建文档**：**严禁**在 `plugins/` 下建 README/CHANGELOG/指南等文档；未获明确要求**严禁**在 `docs/` 下新建文件。

## 四、上游用量与图片结算（必读 `.agents/rules/billing.md`）

触及乘数、上游 `Usage`、`RelayInfo`（`PriceData`/`TieredBillingSnapshot`/`BillingImageCount`/`UpdateImageCount`）或结算前**必读 `.agents/rules/billing.md`**：
- 可控乘数（`n`、`max_tokens` 族、`duration`/`seconds`、分辨率/画质、批次，含 `Extra["parameters"]`、任务 `metadata`、multipart 及 `*uint` 防回绕）设上界（`dto.MaxImageN`、`relaycommon.MaxTaskDurationSeconds`、`maxTokensLimit`）；走 `common/quota_math.go` + `attachQuotaSaturation`（`other.admin_info.quota_saturation`）与 `PriceData.AddOtherRatio`，禁裸 `int(...)`。
- 图片禁按 `data.#`/`len(data)` 计，按非空 `url`/`b64_json`（`openaiImageResponseCount`）经 `UpdateImageCount` 或插件 `image_count` 更新；SSE 仅 `done`/`eof` 可下调，断流禁少扣。
