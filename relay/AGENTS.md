# relay/AGENTS.md — 中转协议、高并发过载保护、流式热路径与任务插件规范

> **适用范围（强制门禁）**：除 `relay/` 子树自动生效外，凡任务触及 `controller/`、`dto/`、`plugins/tasks/`、`ops/task-plugins/`、`pkg/jsplugin/`、`modules/imagegen/`、`common/body_storage.go`、`relaykit/`、`tokenkit/` 或任何上游中转、流式 SSE / WebSocket、请求体缓存与过载保护热路径，动手前**必须**完整遵守本文件规范，并结合仓库根 `AGENTS.md` 执行。若触及计费、预扣、结算、倍率或从上游响应提取 `Usage` / 图片张数，还**必须**完整读取 `.agents/rules/billing.md`（涉及分段/动态表达式计费时同步读取 `pkg/billingexpr/expr.md`）。

---

## 一、中转协议、零值语义与 WebSocket / 流式规范

- **新渠道 `StreamOptions`**：接入新渠道时须确认上游是否支持 `StreamOptions`；若支持，将该渠道类型加入 `streamSupportedChannels`。
- **可选标量字段必须用指针 + `omitempty`（保留显式零值）**：
  - 从客户端 JSON 解析并重新序列化发往上游的请求 DTO 中，所有可选标量字段**必须**定义为带 `omitempty` 的指针类型（如 `*int`、`*uint`、`*float64`、`*bool`）。
  - 客户端未传的字段解析为 `nil` 并在发往上游时省略；客户端显式传入的 `0`、`0.0`、`false`（或如 Codex Responses 请求显式传入的 `store: true` 与 `previous_response_id`）必须保持非 `nil` 并原样转发上游。**严禁**对可选请求参数使用非指针标量 + `omitempty`（会导致零值在序列化时被静默吞掉），也不要无故覆盖客户端显式持久化开关。
- **流式交付计费证据**：原生对话流式输出仅在帧实际写出送达后才计入已交付输出；流中途异常中断时保留已观测到的真实测量值，严禁对未送达客户端的帧做凭空推算扣费。
- **Responses WebSocket 握手前能力准入（防 `101` 后断连与无效 `404`）**：
  - 处理 `GET /v1/responses` WebSocket 升级请求时，**必须在返回 HTTP `101 Switching Protocols` 升级连接之前**，检查用户可用分组中是否存在启用且支持 Responses WebSocket 的渠道（`ChannelSupportsResponsesWebSocket` / `HasResponsesWebSocketChannel`）。
  - 若目标分组无任何支持 WebSocket 的渠道，握手前直接返回 HTTP **`426 Upgrade Required`**，使 Codex CLI 等客户端立即无停顿回退至标准 HTTPS `/v1/responses`（SSE），**严禁先接受 `101` 握手再在 WS 帧内报 `503`**，也严禁在不支持 WS 的上游渠道上误开 `responses_websocket_enabled`。
- **子模块与扩展路由边界（`architecture/boundary_test.go` 门禁）**：
  - `relaykit/` 仅负责跨协议 DTO 与格式转换（内部 JSON 序列化统一使用 `relaykit/relayconvert/kitutil/json.go` 的 `kitutil.*`，严禁引用宿主 `common`）；`tokenkit/` 仅负责文本与图像 Token 计数估算（严禁依赖宿主或 `relaykit/`）。修改二者或其公开 API 后**必须**进入对应子目录执行 `GOWORK=off go build ./...`。
  - 宿主业务代码所有 JSON 编解码必须使用 `common/json.go`（`common.Marshal`、`common.Unmarshal`、`common.UnmarshalJsonStr`、`common.DecodeJson`、`common.GetJsonType`），严禁直接调用 `encoding/json` 的编解码器。
  - 异步生图路由（`/v1/images/tasks`）必须保持由 `modules/imagegen/` 拥有，严禁回流至 `controller/image_async.go`、`service/image_async.go` 或 `router/relay-router.go`。

---

## 二、高并发、过载保护与热路径规范（源自线上慢上传事故与吞吐优化复盘）

1. **请求准入必须在首次读取请求体之前执行**：
   - 用户级并发限制、欠费账户洪泛拒绝（arrears guard）等准入控制，**必须在认证确认身份之后、任何逻辑（包括 `TokenAuth` 内的用户拦截器）读取请求体之前完成**。
   - 对高频刷请求的欠费耗尽账户，账户状态回查必须限频，并允许欠费拒绝判定跨单次查询失败短时维持（但必须设有明确的最大过期时间，防止瞬态故障造成永久误拒）。
   - 任何在准入阶段被拒绝的请求（`401`、`403`、`408`、`413`、`429`、`503`）必须保证 **0 上游请求、0 预扣冻结、0 结算写库**。
2. **有界请求体内存预算与磁盘溢写（`common/body_storage.go`）**：
   - 线上曾因约 1 万条 2–5 MB 慢速上传全部驻留堆内存（占满 16 GB/17 GB），导致 Go GC 占满全部 12 核 CPU、宿主机网卡无法及时排空接收队列而引发全站丢包与 503。
   - 大请求体或内存预算紧张时通过临时磁盘缓存承接，**写入磁盘前（包括整包写入与缓存文件）必须先原子预留磁盘配额**；文件已不存在、读取失败或请求结束清理时**必须对称释放预留配额**（严禁配额泄漏或触发磁盘溢写死循环重试）。磁盘预算耗尽或 I/O 失败时必须快速受控拒绝，**严禁无预算静默回退到大块堆内存分配**。
   - 性能哨兵不仅要看容器物理内存，还须监测 Go 运行时堆压力（`GOMEMLIMIT` 逼近程度）。
3. **上传读取超时与长流生成严格解耦**：
   - 使用 `http.ResponseController.SetReadDeadline` 约束客户端请求体上传阶段的空闲无进展超时与总时长（必须在解压缩层之前生效，覆盖 `gzip`/Brotli/Zstd 与未知长度 chunked 流）。
   - **客户端请求体读取一旦完成，必须立即清除该 ReadDeadline**，确保后续长达数分钟的 SSE / 流式推理响应不会因上传截止时间被误断开。
4. **大请求内存及时释放**：
   - 在协议转换生成上游请求体并收到上游响应后、或流式响应送达客户端后，若不再处于重试窗口且无 attempt 绑定的报告插件依赖原始客户端请求体，应及时释放大体积的解码结构体与原始客户端 Body 缓冲，仅保留必要的轻量元数据（如 reasoning / web search 开关配置）。
5. **后台聚合指标刷盘防死锁与容错**：
   - 高频路径统计（如 `token_routing_metrics`）应在内存中聚合（设容量上限防无界增长）并按秒分批刷库；**批次写入前必须按主键固定顺序排序**以消除 PostgreSQL 并发更新行锁死锁；若单条记录因约束被数据库拒绝，应丢弃坏行并记录日志，不得阻塞后续所有刷盘批次；若刷盘中途遭遇数据库瞬断，须保留尚未刷出的聚合增量待恢复后重试。
6. **计费热路径性能改造边界（零账务偏差铁律）**：
   - 允许在不改变任何计费金额、预扣逻辑与最终结算结果的前提下优化计费数据库写入路径（例如 `speed_billing_inbox` 连接池固定 `MaxIdleConns == MaxOpenConns`、微批合并、可选的 group commit 与 settle linger；激进内存/延迟新开关默认关闭交付）。
   - 此类改动**必须**先完整阅读 `.agents/rules/billing.md`，并在隔离回放压测中用开关前后逐请求、逐表（`logs`、`balance_ledger*`、`speed_billing_receipts`、`speed_billing_usage_buckets`、钱包差额）完全一致的差分报告证明零账务偏差。Schema 变更或定价/预扣语义调整仍须事先请示用户。
7. **渠道管理接口与异步任务渠道编辑陷阱**：
   - 通过管理 API 编辑渠道（`PUT /api/channel/`）时只提交需变更字段（如 `{id, models}` 或 `{id, setting}`，附带 `status` 等多余字段会触发参数错误）；编辑任何异步任务渠道（type 60/61）后，**必须回读确认「上游任务插件」绑定字段未丢失**（一旦为空，调用会全部报 `invalid api platform: 60`）。

---

## 三、JavaScript 任务插件规范 (Task Plugin API v1 Mandatory)

- 在实现、修改或审查任何 JavaScript 任务插件（`plugins/tasks/`、`ops/task-plugins/`）或其宿主运行时（`pkg/jsplugin/`）前，**必须先完整阅读** `docs/plugin-api/v1.md`（含元数据描述编写与多语言翻译规范）；若修改插件契约，须同步核对并保持 `docs/plugin-api/v1.schema.json` 与 `docs/plugin-api/v1.d.ts` 一致。
- **`description` 命名铁律**：`usageSchema` 与 `usageProfiles[].schema` 中的数值型计费字段，其 `description` 在管理界面中直接作为**单价输入框的标签**，因此**必须命名为「计费对象 + 单价」**（例如 `image_count` 写 `Image generation unit price` / `图片生成单价`，绝不能写成 `Generated image count` / `生成图片张数`；`seconds` 写 `Video generation unit price` / `视频生成单价`）。字段实际返回值仍是用量数量。
- 计量单位写在 `unit` 字段；协议范围限制、用量取值来源、默认值与预估结算细节写在代码注释中，不要塞进 `description`。描述须简短、各语言语义等价、不含具体价格数字、无末尾标点。编译、Schema 校验与单测不会检查措辞是否合规，完成插件工作前必须人工逐条复核元数据文案。
- **禁止生成文档文件**：除非用户明确要求，**严禁**在 `docs/` 及其子目录下新建文件；在任何情况下**严禁**在 `plugins/`（含 `plugins/tasks/<plugin>/` 及其所有子目录）下创建 README、CHANGELOG、使用指南等任何格式的文档文件。

---

## 四、中转层上游用量提取与图片结算红线（必读 `.agents/rules/billing.md`）

凡在渠道适配器、响应处理器、流式解析器或任务插件中触及请求计费乘数、上游 `Usage` 提取、`RelayInfo` 计费字段（`PriceData`、`TieredBillingSnapshot`、`BillingImageCount`、`UpdateImageCount`）或结算逻辑，**必须先使用文件读取工具完整阅读 `.agents/rules/billing.md` 全文**（详见根 `AGENTS.md` 的 **Billing rules (mandatory read gate)**）：

- **计费乘数严格上界与安全转换**：所有用户可控或上游/媒体头可控的计费乘数（`n`、`max_tokens` 族、`duration`/`seconds`、分辨率/画质、批次数量，含 `Extra["parameters"]`、任务 `metadata` 与 multipart 表单路径）必须设严格上界（复用 `dto.MaxImageN`、`relaycommon.MaxTaskDurationSeconds`、`maxTokensLimit`，注意 `*uint` 同样必须设上界防超大无符号数回绕成负数 credit）；所有额度取整与转换统一走 `common/quota_math.go`（`QuotaFromFloatChecked` / `QuotaRoundChecked` / `QuotaFromDecimalChecked` 及钱包专用的 `WalletQuotaFromDecimalStrict`），严禁裸 `int(...)` 强转，并通过 `attachQuotaSaturation` 记录 `other.admin_info.quota_saturation`；动态倍率统一走 `PriceData.AddOtherRatio`。
- **上游图片计费张数铁律**：严禁用 `gjson` 的 `data.#` 或 `len(data)` 统计结构长度，必须按有效图片载荷（非空 `url` / `b64_json`，参考 `openaiImageResponseCount`）经 `RelayInfo.UpdateImageCount` 或任务插件 `image_count` 更新；SSE 流仅在上游正常结束（`done`/`eof`）时才允许下调张数，客户端主动断流严禁少扣费。
