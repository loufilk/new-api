# 特殊页面的实际验收前置条件

本表核对页面索引中原先 6 个 guest、1 个 member 无直接链接的路由。状态来自当前页面、后端处理器、隔离 fixture 和 QA supervisor 源码；浏览器实际操作结果由独立 UI 记录给出。

本轮已为 reset、reset_alias、payment、setup 增加 `POST /__qa/flow` 固定入口：reset/payment 只从私有 fixture 读取目标，再 303 导航至同源实际页面；setup 通过 HttpOnly selector 切换到独立 4302 实例，使用 `speed_canvas_setup` 数据库和 Redis DB 2。模型 provider 的 `/pay` 已支持表单 POST，付款记录的 provider 地址改为相对同源 `/__qa/provider/pay`。恢复旧 fixture 时只更新 `QA-PUBLIC-PAYMENT`、agent 88103、旧 loopback provider URL 同时匹配的那一条记录。新的 readiness 与浏览器记录决定各路径实际完成状态。

本地运行 `20261208T033014Z-qlp4ghy9` 已实际启动：主站、Canvas、独立 setup 的 readiness 均为 HTTP 200；setup API 实测 `initialized=false`、`root_init=false`、`database_type=postgres`。QA session → 主站原始 Cookie → refresh → 用户与设置 API 的 HTTP smoke 已通过。对应证据为 `results/local/20261208T033014Z-qlp4ghy9/summary.json`，运行中的主站二进制 SHA-256 为 `1d7b7ff434dd6737714d4e650fc7676090739354cd67a56a30e76b8ac4b1c399`。

| 路由 | 现有 fixture 能覆盖的内容 | 完成成功路径所需条件 | 核对结论 |
|---|---|---|---|
| `/reset` | `reset` 用户已经通过 `model.IssuePasswordRecovery` 签发 6 小时有效的一次性 token；可打开真实恢复页并提交真实 `/api/user/reset` | 从私有 fixture 的 `records.reset_urls.reset` 经受控同源入口导航；第一次成功后该 token 不能重用 | 可完成本地真实恢复，无需发送真实邮件。当前交互是点击确认后由服务端生成密码，再显示和复制；没有用户输入新密码步骤 |
| `/user/reset` | 独立的 `reset_alias` 用户和独立一次性 token；同一 `ResetPasswordConfirm` 组件与真实重置 API | 从 `records.reset_urls.reset_alias` 导航；与 `/reset` 使用不同用户，避免一次性 token 相互影响 | 可覆盖旧邮件链接兼容路径、生成密码、复制、返回登录与重复提交拒绝 |
| `/agent-pay/$publicID` | 已通过真实 `CreateAgentSimplePaymentOrder` 创建 `QA-PUBLIC-PAYMENT`，额度 500000、售价 1000 分，私有 URL 包含 fragment token；页面真实 POST `/public-api/agent-pay/:id` | 从私有 `records.payment_url` 导航，不能省略 `#token=...`；本地 provider `/pay` 需接受真实表单 POST | 可以验证订单详情、待支付状态、付款按钮与本地支付展示页。合成上游不产生真实支付成功通知，因此不能把展示页访问记为支付到账 |
| `/setup` | supervisor 已为 `speed_canvas_setup` 创建独立数据库名；主实例已经初始化 | 在同一 supervisor 中先迁移该独立数据库，再启动另一个 Go 实例，例如 4302；独立 Redis DB，确认 `/api/setup` 返回 `status=false`、`root_init=false` 后才进入向导 | 必须使用独立未初始化实例。主实例 `/setup` 的跳转不能充当初始化向导成功验收 |
| `/oauth` | 不带有效微信 code 可验证错误反馈和返回登录；指定 `provider=wechat` 会真实调用 `/api/oauth/wechat` | 启用并配置微信桥接服务，使 `/api/wechat/user?code=...` 返回合法身份；当前模型 provider fixture 没有该端点 | 此路由是微信兼容回调入口，不是统一 OAuth 成功入口。当前 fixture 可覆盖拒绝路径，完整成功流程需要对应身份服务 |
| `/oauth/$provider` | 缺 code 时前端反馈并返回登录；错误/过期 state 由真实 `/api/oauth/:provider` 拒绝 | 相应 provider 已配置启用；通过真实 `/api/oauth/state` 生成有效 flow，再完成对应授权服务的 token/身份交换；绑定/验证还要求发起 flow 的同一主站会话 | 当前 seed 未配置 OAuth provider 或有效 OAuth flow。可直接验证错误与过期 state；provider 成功、取消及绑定弹窗完整路径应另建明确的本地身份 provider fixture 或使用已授权外部 provider |
| `/oauth/plugin/$key/callback` | 已登录普通用户可打开页面，但真实回调 API 的权限判断会拒绝；root 可验证无效 state/没有登录 flow 的错误反馈 | 合法插件 key、真实插件登录 flow、具有 `ChannelSensitiveWrite` 权限的会话、插件登录服务及其返回的 callback 参数 | 页面在 authenticated 路由层；完成回调 API 要求渠道敏感写权限，普通 member 不是成功操作角色。`records.plugin_key=sora` 只提供 key 名，不能替代有效插件登录 flow |

## QA 会话入口审查

`/__qa/session` 只接受固定 synthetic root/member/agent/mfa 角色，并校验 fixture 所有权、固定用户 ID 和用户名。POST 检查同源 Origin 与 Sec-Fetch-Site；密码只在服务端内存中从私有 fixture 读取，经真实 `/api/user/login` 校验。MFA 角色另调用真实 `/api/user/login/verify`，不直接签发会话。

入口仅转发主站原始 `new_api_refresh` 与 `new_api_has_session` Set-Cookie；303 整页跳转后，前端冷启动通过真实 `/api/user/auth/refresh` 恢复 access token 和用户身份。当前代码的 bootstrap smoke 覆盖原始 Cookie → refresh → 用户与 Canvas 管理 API，并标记 `password_ui_submission_exercised=false`。

MFA helper 自动完成 TOTP，仅证明真实 API 验证和 MFA 账户会话可用；`/otp` 的输入、验证错误、倒计时和返回登录仍需独立的真实 challenge 页面交互。

## 依据

- 页面：`web/src/routes/(auth)/oauth.tsx`、`web/src/routes/oauth/$provider.tsx`、`web/src/features/channels/components/plugin-login-callback.tsx`。
- 密码恢复：`web/src/features/auth/reset-password-confirm/index.tsx`、`model/password_recovery.go`、`controller/misc.go`。
- 付款：`web/src/features/agent-payment/index.tsx`、`ops/qa/speed-canvas-integration/fixtures/seed.go`。
- 初始化：`controller/setup.go`；必须保持主站已初始化数据库不变。
- 权限：`router/channel-router.go` 的 `/plugin_login/callback` 要求 `authz.ChannelSensitiveWrite`。
- 冷启动：`web/src/lib/auth-session.ts` 的 `bootstrapAuthentication`、`resolveAuthentication`；Cookie：`service/auth_session.go`；同源要求：`middleware/auth_origin.go`。
