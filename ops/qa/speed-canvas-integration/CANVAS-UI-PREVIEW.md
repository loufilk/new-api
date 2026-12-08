# Canvas 真实浏览器联调入口

## 两种独立记录的运行模式

原双端口模式中，主站公有地址为 `http://localhost:3000`，Canvas 公有地址为 `http://localhost:4301`。已完成的 49 项真实授权、Key 和账务检查位于 `results/local/20261208T030904Z-qlp4ghy9/canvas-flow-1796699630660327425/summary.json`。`canvas-flow.py` 保留这两个地址的固定守卫。

Sites 当前只管理一个预览入口，浏览器必须使用 CLI 实际返回的 `http://127.0.0.1:4173/`。同源模式把两个原应用的公有 URL 正式配置为该入口，用固定服务选择器完成浏览器联调，结果标记为 **同源集成测试**。服务仍分别在主站 4300、Canvas 4301 上运行，Canvas 的内部 NewAPI 地址仍为 `http://127.0.0.1:4300`。

`run-local.py` 默认保留双端口模式。当前 `preview/package.json` 的 `dev` 明确附加 `--canvas-same-origin-preview`，`dev:dual-port` 保留原启动命令。同源模式必须提供 `QA_BROWSER_PUBLIC_URL`，其值由已返回的 Sites 预览 URL 确认，不能自行改用其他主机名或端口。CLI 后续返回不同 URL 时，应停服并按该精确 URL 重新配置。

统一启动使用 `QA_REFRESH_BUILD=1` 重新嵌入最新 `web/dist`；服务恢复到 ready 后由浏览器执行实际页面操作。模式切换和构建都通过同一个 supervisor 完成。

## 真实授权与页面路由

`/__qa/index` 的 Canvas 区域提供三个固定同源 POST 入口：

| 按钮 | 实际目标 | 使用条件 |
| --- | --- | --- |
| 打开真实 /logged-out 匿名页 | Canvas `/logged-out` | Canvas 已启动 |
| 打开真实无效 callback 页 | Canvas `/api/auth/callback`，不附加参数 | Canvas 已启动，原服务返回 400 |
| 进入 Canvas 真实授权流程 | Canvas `/api/auth/login?return_to=%2F` | 明确启用同源模式 |

只有固定枚举可以选择服务，目标参数不能指定任意 URL。POST 沿用 QA helper 的 Origin 和 Fetch Metadata 校验。辅助 Cookie 仅决定把请求交给哪个原应用，不保存身份、密码、会话或密钥。

同源模式的固定导航规则为：

| GET / HEAD 入口 | 转发到 | 下一页面的默认应用 |
| --- | --- | --- |
| `/canvas-link` | 主站 4300 | 主站 |
| `/api/auth/login` | Canvas 4301 | Canvas |
| `/api/auth/callback` | Canvas 4301 | Canvas |
| `/console`、`/console/` | 主站 4300 | 主站 |
| 其他原始路径 | 当前选择的服务 | 保持当前选择 |

登录后的原 Canvas 应用会生成 state、写入原始授权 Cookie，跳转到主站 `/canvas-link`，由真实用户点击授权后返回 Canvas callback。共享密钥交换、用户绑定、专用 Key、Canvas 会话和写请求 Origin 校验都由原服务执行。代理不复制应用会话，不改 state、code、Origin、原始应用 Cookie、HTML 或 JSON；仅附加 QA 服务选择 Cookie。

同源服务选择 Cookie 在同一浏览器的所有同源页面间共享，因此实际验收使用一个活动页面。`/__qa/` 辅助入口一直由 QA 服务响应；“返回主站实例”或选择测试角色可以恢复主站。

## 公网配置与回到原模式

同源启动后，supervisor 用固定合成管理员 `88101` 通过真实 `/api/user/login` 登录，并调用 `/api/option/canvas-link` GET/PUT/GET 修改和核对公开配置。修改字段只有 `site_url` 与 `redirect_uris`：前者使用精确预览 origin，后者明确加入预览 `/api/auth/callback`，并保留原 `http://localhost:4301/api/auth/callback`。

初始公开配置保存到私有运行目录的 `canvas-public-profile.private.json`。后续关闭同源 flag 时，通过同一真实管理员 API 恢复该公开配置；共享密钥、分组、Key 命名与 TTL 不参与此次修改。公开运行摘要记录所用地址、模式、配置来源与真实 API readback，不包含密码或令牌。

在同源模式中，主站 Canvas `site_url` 和主站首页都是预览根地址，不能仅凭 `/` 区分两个应用。浏览器从上述固定 POST 按钮开始 Canvas 授权。主站实际独立分站侧栏地址与生产跨 origin Cookie 行为由双域部署验收处理。

## Canvas 返回控制台的兼容入口

原版 Canvas 的 `apps/studio-server/src/auth/routes.ts` 中，`sessionRoute` 将 `console_url` 设置为 `${newapiPublicUrl}/console`。主站前端路由表没有 `/console`，实际概览路径为 `/dashboard/overview`。

主站 `router/web-router.go` 在现有插件分发和静态文件检查之后，为 GET/HEAD 的精确 `/console`、`/console/` 返回 302 到 `/dashboard/overview`。查询参数经 URL 编码后保留，目的路径固定；`/console/*`、其他方法、插件已处理的请求和禁用前端的构建维持既有行为。回归测试位于 `router/web_console_redirect_test.go`，实际 Canvas 返回按钮的浏览器结果另存于浏览器验收记录。

## 两次 UI 请求的只读账务核对

私有 state 下的 `control.json` 只接受以下固定动作。supervisor 在自己管理的网络环境执行固定脚本，外部无需另启数据库进程。

| action | 固定脚本与参数 | 作用 |
| --- | --- | --- |
| `ui-billing-baseline` | `ui-billing-readback.py --phase baseline` | UI 请求前保存只读金融快照；已有 baseline 时拒绝覆盖 |
| `ui-billing-after` | `ui-billing-readback.py --phase after` | UI 请求后按 request ID 核对新增收据、消费日志、钱包、Key 与订阅增量 |
| `canvas-flow` | `canvas-flow.py` | 原双端口模式的真实协议回归；同源模式拒绝运行此动作 |

脚本固定读取 PostgreSQL 18.6 / 56561 / `speed_canvas_ui` 中六个合成账户，使用 `REPEATABLE READ READ ONLY` 事务和明确字段白名单。收据 payload、Key 内容、会话、凭证、原始日志内容均不读取。钱包来源按三个账户与流水核对；订阅来源按未变更计费周期的用量核对；Key ID 0 的页面请求不要求 API Key 计数。

缺少 baseline 时，`after` 结果标记 `history_only`，报告已保留的逐请求历史核对；钱包前后差额仅在存在真实 baseline 时记录为已测量。新增请求的实际数量、request ID、quota 和差异列表由运行结果给出，不能将预期数量当成已执行请求。

## 审查依据与验证记录

认证辅助服务沿用固定测试身份、服务端同源校验、真实登录和应用 Cookie，不在浏览器 URL、HTML 或公开日志传递凭证。参考 2026-12-08 查阅的 [OWASP ASVS 5.0.0](https://asvs.owasp.org/)、[Authentication Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html)、[Session Management Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)、[CSRF Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Cross-Site_Request_Forgery_Prevention_Cheat_Sheet.html) 和 [OAuth2 Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/OAuth2_Cheat_Sheet.html)。

Python 语法、Go HTTP 回归和真实启动 smoke 分别落在源检查、`results/console-redirect/` 和各次 `results/local/<run>/summary.json`。HTTP smoke 核对真实匿名 SPA 和原 callback 400，浏览器渲染、授权点击和模型请求以 `results/browser/` 中的实际操作记录为准。
