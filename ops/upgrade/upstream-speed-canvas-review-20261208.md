# 官方修复选择性移植与速度优先取舍

核对日期：2026-12-08（Asia/Shanghai）。开发分支 `feat/speed-canvas-integration-20261208` 从 `9cc84b106bcc01cad5e029861af9a79fd24d934f` 创建。官方 `QuantumNous/new-api` 最新提交经 GitHub 核对为 [`6e40d9a639ff048ac4e0ac6634b724a8c16215cb`](https://github.com/QuantumNous/new-api/commit/6e40d9a639ff048ac4e0ac6634b724a8c16215cb)。共同祖先为 `c27abf36268001ebfcf4f478ba0f7bae1c19de22`，官方独有提交 26 个。

## 1. 本轮采用的方案

按实际行为补两个协议与用量缺口：Claude 工具顶层组合 schema 转换，以及 Gemini 缺失 completion usage 时的音频估算。普通 schema、已经报告用量的 Gemini 响应保持短路径；没有新增请求级 SQL、Redis 调用、定时器或配置开关。

此前速度分支已经覆盖任务查询、流错误处理、首内容计时、页脚清洗等多项官方修复。本轮继续使用我方 speed billing、身份归属、渠道选择及现有管理接口，不通过整包 merge 覆盖这些实现。官方邮箱/密码重置安全提交由主审选择性适配精确匹配、存储地址投递与失败清理，保留我方持久化 auth flow、epoch 与会话撤销。

### Claude 工具 schema

来源：[`5ff8157d`](https://github.com/QuantumNous/new-api/commit/5ff8157dd22cf37764cb963bd455bbf6687d3ec3)。Claude 不接受工具 `input_schema` 顶层的 `oneOf`、`anyOf`、`allOf`；此前我方 helper 仅补 `type` 和 `properties`，这类 Responses/Chat 工具请求仍会失败。

本轮按官方兼容规则合并顶层与分支属性：同名不同定义放入属性内部的 `anyOf`，`oneOf`/`anyOf` 的必填字段取交集，`allOf` 取并集，并保留顶层必填项及其他关键词。转换诊断记录 `claude_top_level_schema_union_flattened`，便于解释组合约束被放宽的情况。

速度方面做了两处简化：直接利用已有 JSON 解码识别顶层组合关键词，普通 schema 不再进入第二次扫描；需要合并时，每个属性变体只解码一次，语义去重复用解码结果，避免比较循环中重复解码。普通 schema 保留原始字节及属性顺序。

实现位于 `relaykit/relayconvert/internal/shared/claude/schema.go`，三个转换入口同步适配；原始 schema 和 Responses 工具转换回归覆盖普通输入不变、组合字段、必填交并集、重复变体及转换诊断。

### Gemini 音频用量

来源：[`3333fc67`](https://github.com/QuantumNous/new-api/commit/3333fc67661f35eed392e3e8cb2bc9fe7277c638)。原分支把任意非空 MIME 的 `inlineData` 当作图像，在缺 completion usage 时每段补 1400 token；大量短音频段会因此被明显高估。

本轮只把非空 `image/*` 载荷计为图像。可测量的 16 位 PCM 音频根据有效 base64 字节数、采样率、声道数计算时长，再按每秒 25 audio token 估算；Google 的[官方定价文档](https://ai.google.dev/gemini-api/docs/pricing)确认该音频 token 计量规则。无可测时长的音频与其他媒体不再冒充图像。base64 校验直接返回解码长度，不创建解码后的媒体副本。

本轮保留既有的 1400 图像 token 兜底和文本估算优先级；实际价格继续由被冻结的计价表达式决定。估算音频写入 `CompletionTokenDetails.AudioTokens` 和 Gemini 计费证据，使 `ao` 得到正确类别，旧的 AUDIO 明细会在应用兜底时被替换或清除，避免重复累计。token 转换使用既有饱和转换函数。

已经有上游 completion 用量的非流响应直接返回；流式响应先合并累计用量，已有 completion 用量后停止额外媒体扫描和文本留存。失败、中断、未完成的流继续只保留 provider 已报告的用量，不把本次媒体估算插入失败退款/恢复路径。仍使用我方 `OriginModelName` 作为本地估算身份。

实现位于 `relay/channel/gemini/relay-gemini.go`；新增 `relay_gemini_inline_usage_test.go` 覆盖 PCM、不可测音频、损坏数据、图像、空载荷、非流/流、prompt-only 与完整上游 usage、过期 AUDIO 明细，以及流中错误。

## 2. 26 个官方提交的逐项处理

“已有”表示源码存在相应行为，不要求上游 SHA 成为我方祖先。

| 官方提交 | 内容 | 本分支处理与源码依据 |
| --- | --- | --- |
| [`6e40d9a6`](https://github.com/QuantumNous/new-api/commit/6e40d9a639ff048ac4e0ac6634b724a8c16215cb) | 页脚 HTML 清洗 | 已有 `web/src/components/layout/components/footer-html.ts` 的 DOMPurify、外链 target/rel 规则；`footer.tsx` 实际调用该 helper。保留现实现。 |
| [`080997bf`](https://github.com/QuantumNous/new-api/commit/080997bf237508908ceac2f95b4721daa5c06b4e) | Claude 已开始流不再重试，输出流错误 | 已有 `relay/channel/claude/relay-claude.go` 的 stream failure/SkipRetry 与 `controller/relay.go` 已写响应保护，并保留隐私和多协议终态处理。 |
| [`5911c8cc`](https://github.com/QuantumNous/new-api/commit/5911c8cca84a5efc3b39d63499aaf0116cd061df) | Redis 限流请求取消记 499 | 已有 `middleware/rate-limit.go` 的 `requestCanceledByClient`，IP 与用户限流均区分取消与 Redis 故障。 |
| [`5f56c685`](https://github.com/QuantumNous/new-api/commit/5f56c685d471ae49a6917b8930688aec27b5f3c3) | Gemini finish_reason 集中终态帧 | 已有 `GeminiChatStreamHandler` 的 `finishEmitted`、内容帧清空 finish reason 和统一末帧。保留我方工具索引/失败处理。 |
| [`16369071`](https://github.com/QuantumNous/new-api/commit/16369071a17e9a34615d5fb6068a215ef25bd6c6) | `/pg/` 路径归一 | 已有 `common.NormalizeRelayPath`，分发、重试、relay info 及适配器均使用。 |
| [`1c0b4d64`](https://github.com/QuantumNous/new-api/commit/1c0b4d64714184408403fa8c9b7ff584575386cd) | 订阅结算超额封顶，不再整笔拒绝 | 保留我方速度语义：`model/speed_billing_settle.go` 按原订阅/周期记录实际用量，允许用量超过额度；`service/speed_billing.go` 从耗尽订阅切至下一来源，并保留钱包溢出设置。官方“封顶并记录未覆盖部分”会改变当前收费用量合同，故不直接移植。 |
| [`0d0d396f`](https://github.com/QuantumNous/new-api/commit/0d0d396f487206da2170436dd80e9353208562da) | 待处理任务改正向 status 查询 | 基线已移植。`model/task.go` 使用四个在途状态的 `IN`，同时保留我方 `UNKNOWN` 排除与 `settlement_pending=false/NULL`。 |
| [`b6977863`](https://github.com/QuantumNous/new-api/commit/b6977863258161e6f8e3a574c39d55920a2034ac) | 首个非空内容计时 | 已有 `WithFirstResponsePredicate`、`hasOpenAIStreamOutput` 及对应回归。 |
| [`f0c94957`](https://github.com/QuantumNous/new-api/commit/f0c94957fda7c60da9d3a354875cfdf4e7a45e6a) | 火山渠道可拉取模型列表 | 已有 `web/src/features/channels/constants.ts` 的类型 45 拉取支持。无需重复改 UI。 |
| [`04dfcbb7`](https://github.com/QuantumNous/new-api/commit/04dfcbb7128982d78b63a2ecb15f6d20c7305f44) | AGENTS 说明调整 | 保留当前仓库规则；不以移植上游说明覆盖本项目账务、隔离测试及部署约束。 |
| [`94446442`](https://github.com/QuantumNous/new-api/commit/944464420b831fb04ed407bab0203b57e2a0b438) | 插件按路由开关最终实现 | 属于跨插件宿主、渠道配置和前端的新能力，本轮不引入额外选择项与路由分支。 |
| [`d35242c5`](https://github.com/QuantumNous/new-api/commit/d35242c55f2519664394ba253af6b0b6eff18ace) | Kling 插件 1.2.1 发布 | 版本发布项；独立于此次通用速度和 Canvas 接入，不跟随主程序升级自动替换生产插件。 |
| [`50a97670`](https://github.com/QuantumNous/new-api/commit/50a9767024d11560558c1958ba6491e2c138eabd) | 未配置模型 404、暂不可用 503 | 已有 `middleware/group_model_error.go` + `model/channel_model_support.go` 的定制实现，检查授权组范围、禁用能力与原生插件错误边界；保留短超时/不确定 503。 |
| [`5456425f`](https://github.com/QuantumNous/new-api/commit/5456425f98d8c64a5caedfd6e1398339c7edbc46) | 撤销旧插件路由开关 | 与被撤销提交一起不移植；只看官方最终状态。 |
| [`92866e5e`](https://github.com/QuantumNous/new-api/commit/92866e5eac0c20b534d487c0d48ae49620297da9) | 旧插件路由开关 | 已被上游撤销，最终能力归入 `94446442` 后续独立评估。 |
| [`bea36164`](https://github.com/QuantumNous/new-api/commit/bea3616473070fc1c6060e4b029fd66429c1d5f8) | 高级自定义/插件选择 Responses→Claude 转换 | relaykit 已有转换器与普通 Claude 入口；官方增加的是配置白名单、适配器及 UI 选项。本轮暂不扩大渠道配置功能。 |
| [`d6ab606b`](https://github.com/QuantumNous/new-api/commit/d6ab606bd361fb96f14b1eabd7707103a800e667) | MiniMax-H3-Max 插件 | 新 provider 功能按实际渠道需求独立安装/验证，不增加本轮通用入口工作量。 |
| [`dc2750cd`](https://github.com/QuantumNous/new-api/commit/dc2750cd5d233efc4ad0f855c91431c39f992ff1) | 独立 pluginkit 使用本地 relaykit | 与模块拆分配套，保留现有可构建模块图。 |
| [`5ff8157d`](https://github.com/QuantumNous/new-api/commit/5ff8157dd22cf37764cb963bd455bbf6687d3ec3) | Claude 顶层组合 schema | **本轮移植并优化普通路径**，见 §1。 |
| [`0c1be7b1`](https://github.com/QuantumNous/new-api/commit/0c1be7b1a97f07a36ef50072381abb2b6aac9432) | 提取 pluginkit 独立模块 | 属于工程结构重排，未提供本分支吞吐收益依据；不与接入和计费升级捆绑。 |
| [`caa32a30`](https://github.com/QuantumNous/new-api/commit/caa32a3012fad325b51c737f3d4c897671742a27) | Claude SSE data 多余换行 | 已有 `relay/helper/common.go` 的完整 `event: ...\ndata: ...\n\n` 帧写入，保留写错误返回。 |
| [`3333fc67`](https://github.com/QuantumNous/new-api/commit/3333fc67661f35eed392e3e8cb2bc9fe7277c638) | Gemini 音频不再冒充图像 | **本轮适配移植**，保留失败流只计实测用量，见 §1。 |
| [`5f8525d8`](https://github.com/QuantumNous/new-api/commit/5f8525d83ce2d0bd5ca339be9f22d792bf20160f) | Claude thinking_tokens 映射 reasoning_tokens | 已有 `relaykit/dto/claude.go:GetThinkingTokens` 的上下界约束与 Claude→OpenAI 非流/流转换，并保留 usage 合并。 |
| [`00056f5d`](https://github.com/QuantumNous/new-api/commit/00056f5db7cc672155eec76d22623c78a16ce6ef) | 精确邮箱匹配、重置码原子消费和存储邮箱投递 | **本轮选择性适配**：主审修复登录/恢复入口的精确匹配、存储原地址投递、失败仅撤销对应 flow、JSON wrapper 与旧验证码常量时间比较。保留我方数据库 auth flow 原子消费、auth/email epochs 及会话撤销，不换成官方进程内 map。涉及 `common/verification.go`、`controller/misc.go`、`model/user.go` 等账号文件。 |
| [`fde819b0`](https://github.com/QuantumNous/new-api/commit/fde819b05adfb057059f5efddf24b74fbdf97160) | 匿名查询分组跳过用户读取 | 已有 `controller/group.go:GetUserGroups` 的 `userId > 0` 分支，保留分组可见性和配置快照。 |
| [`81c1fd20`](https://github.com/QuantumNous/new-api/commit/81c1fd20efade39a5d5692c8018dfef4cfb30e1d) | 模型排序弹窗仅打开时读取设置 | 我方 `ModelSquareOrderDialog` 关闭时不挂载 editor，打开后只读 `getModelSquareOrder` 专用接口。比拉取全量系统 options 更小。 |

## 3. 做减法的具体边界

1. **不重复引入已有功能。** 源码等价即可；多移植一层 hook、查询或兼容包装没有收益。
2. **不为官方 SHA 一致改动资金来源。** 速度模式允许估价误差和结算超额，仍保留原 Key、订阅周期与原计价证据；不恢复每请求 PG 预扣链。
3. **现有未配置模型判断仍只在失败路径查询。** 当前可用渠道映射缺少禁用能力，直接用其 miss 判 404 会把临时停用误报为不存在。保留已有一次有界权威查询，不再叠加官方同类查询。若未来故障流量在这里形成热点，可利用后台已加载的完整 abilities 生成配置存在性快照；需要和权限/配置版本一起更新，不能用可用性缓存替代配置事实。
4. **不增加一般请求媒体开销。** 非流已测用量直接返回，流式有累计 completion 后停止兜底扫描；普通 Claude schema 不做 flatten 所需的额外解析。
5. **模块拆分和 provider 新增按需独立。** 它们会扩大渠道 UI 和协议验收范围，不是此次降低同步扣费成本或部署 Canvas 分站的前提。

## 4. 验收与升级影响

本次两项移植没有数据库迁移、配置迁移、运行参数、钱包格式或新外部依赖。生产升级仍执行当前速度分支的 migrate/serve、旧请求排空与 worker 顺序，详见 `ops/upgrade/soleapi-speed-review-20261208.md`；不能把这两项局部兼容修复等同于对整次生产升级的验收。

按本轮要求，代码修改阶段只进行格式化和补丁检查，测试与构建在全体代码完成后统一执行。建议定向验收：

- relaykit：`internal/shared/claude` 的 schema 回归、`internal/toolconv` 的工具转换回归，以及 Chat/Responses→Claude 相关转换测试。
- relaykit 独立构建：在 `relaykit/` 中执行 `GOWORK=off go build ./...`，确认没有依赖根模块的隐式替换。
- Gemini：本轮新增 inline usage 回归，并连同已有终态/流错误回归验证，确认成功兜底和失败只计实测的边界。
- 前端既有等价项：在统一浏览器检查中确认页脚、模型排序、火山模型拉取的实际入口与表现。

构建结果、运行证据和本轮其他模块问题应追加在统一 QA 记录，不在本报告提前标记通过。
