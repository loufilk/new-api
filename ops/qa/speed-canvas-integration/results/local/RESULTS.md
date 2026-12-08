# im.23 实际主站隔离联调准备

被测源码：`44b4bb5a4f68db725417e0b3b60005f2e30d7ea3`，tree `d3dc33b9ac61ed90881e95cf76e9e3ca441c0599`。应用版本为 `v1.0.0-rc.51.chuanapi.im.23`。

## 最新运行

`20261208T040541Z-qlp4ghy9/` 已在原隔离数据上重新构建并启动。生产前端包含 `/about` 和七种语言的 mdash 修复，Go 包含精确 `/console` 兼容入口；摘要记录 `44b4bb5a` 及工作区修复。主站二进制 SHA256 为 `bea55a91d465a2ec8f4027cd97a87be7ba77528d2960e3d6c419e2742c80e5af`，前端 index.html SHA256 为 `4ff8b8cd26c386128038fd802e05ec608dbe268b3d438391520c8b9293a26a41`。Sites CLI 返回的精确浏览器入口为 `http://127.0.0.1:4173/`。

本轮真实 HTTP smoke 成功，root/member/agent/mfa 四角色均完成应用登录、原始 Cookie 传递和真实 refresh；MFA 的真实 TOTP API 验证成功，细节记入脱敏 `qa-session-bootstrap.jsonl`。Canvas health 为 200；独立 setup 实例返回 `initialized=false`、`root_init=false`、`database_type=postgres`。既有 49/49 Canvas 协议与逐请求对账证据保留在首次长运行目录，最新摘要通过 `prior_canvas_flow_driver` 引用该成功结果。

本次明确启用同源 QA 模式。真实管理员配置 API 已写入并 GET 核对主站 Canvas 地址 `http://127.0.0.1:4173`，同时允许该入口和原 `http://localhost:4301` 的 callback。Canvas 原匿名 SPA 经固定 POST selector 返回 200，原无效 callback 页返回 400，随后成功切回主站；该 HTTP smoke 未创建或复制 Canvas 登录会话。实际浏览器授权与操作继续记录在浏览器结果目录。

随后实际浏览器完成 Canvas 文本和图片生成各一次。请求前后只读快照的 85 项检查全部通过，新增两笔消费共 5,080 quota（$0.01016）；原 Canvas Key 1 复用，钱包 paid、用户 used、Key used、收据、日志和流水完全一致，其他账户及订阅无增量。详情见 `UI-BILLING-RESULTS.md`。返回控制台按钮经真实 `/console` 跳转至主站概览，页面显示的 9 次请求与 $0.0408 累计消费和数据库一致。

## 已执行结果

首次运行证据目录为 `20261208T030427Z-qlp4ghy9/`，恢复验证目录为 `20261208T030637Z-qlp4ghy9/`。两次 supervisor 都正常 exit 0，NewAPI 优雅关闭 exit 0。

| 项目 | 结果 |
| --- | --- |
| 完整主站构建 | Go 1.27.4，`GOMAXPROCS=2`、`go build -p 1`，含生产前端 |
| 应用二进制 SHA256 | `fa6776085f518144f048c763ece2b28bc177a8945f586aec77f79470068d3aaa` |
| 前端 index.html SHA256 | `2c97fdb9ce7144ec93d1ada0f9fd6394c74e4c304b8c5da10e41a82be22d5de9` |
| 数据库与缓存 | PostgreSQL 18.6、Redis 8.8.0；PG fsync/synchronous_commit/full_page_writes 均 on |
| im.22 升级 | 使用固定 `3d7c6268` 二进制创建原 schema 后迁移两次；两次原钱包、Key、价格快照均保持一致 |
| 新增表 | `canvas_link_codes`、`canvas_link_bindings` |
| fresh 迁移 | 执行两次，两张 Canvas 表均存在，重复 schema 一致 |
| fresh / upgrade 最终 schema | SHA256 均为 `e079e34e246a1325d6c7c72ddc4f99f644101d14dc3b00a4702a373167c0bd3b` |
| 页面 fixture | 6 个真实本地账户，包含 root/member/agent/MFA/两组恢复流程；22 项业务记录引用 |
| 实际 HTTP | `/api/readyz`、`/api/status`、`/sign-in`、`/__qa/index`、合成图片均 HTTP 200 |
| 实际登录与鉴权 | root 用户密码登录成功，随后真实 `/api/user/self`、`/api/option/canvas-link` 均 HTTP 200、success=true |
| 恢复机制 | 停服后重启同一隔离 PG/Redis 与固定已构建应用成功，无重复迁移或重新 seed |

`summary.json` 保存每轮结果；首次运行还保存脱敏的升级前后账户/Key/价格快照与构建日志。运行账户密码、API Key、Cookie、授权码、共享密钥和实际数据库目录均留在私有运行目录，未放入本证据目录。

## 浏览器入口和 supervisor

`../../preview/package.json` 的 dev 当前显式加入 `--canvas-same-origin-preview`，用于固定预览入口的下一轮真实浏览器验收；`dev:dual-port` 保留 `run-local.py --resume-latest --with-canvas --with-setup` 原流程。支持 Sites preview 附加的 `--host`、`--port`、`--strictPort`。各服务由一个 supervisor 在相同网络环境中启动：主站 4300、Canvas 4301、初始化实例 4302、前端入口默认 3000、PostgreSQL 56561、Redis 56562、模型上游 fixture 56564。

`/__qa/index` 根据源码页面清单分角色呈现实例；最初为 158 个，修复并重新纳入 `/about` 后为 159 个。可填入有效模型 ID 的链接已替换，密码恢复和支付采用同源 POST 读取私有 fixture 后跳转真实页面，令牌不写入索引及公开证据。OAuth 会话入口显示必要前置状态。主站页面与全部管理/登录/账务 API 都走真实 NewAPI。

启动时可设置 `QA_PUBLIC_URL` 与 `QA_CANVAS_PUBLIC_URL`；默认是 loopback 开发地址。正式 HTTPS 预览来源通过 `QA_PUBLIC_URL` 进入主站 Secure Cookie 与可信 Origin 配置。`--with-canvas` 使用独立 `speed_canvas_studio` 数据库并运行 Canvas 原始迁移及服务。

运行时，supervisor 读取其私有 state 目录中的 `control.json`。固定 `canvas-flow` 动作在双端口模式执行真实协议 driver；`ui-billing-baseline` 和 `ui-billing-after` 执行固定只读金融快照与增量核对。各次退出状态与脱敏结果都保存在本次证据目录。具体模式、完整授权入口、配置恢复和只读账单流程见 `../../CANVAS-UI-PREVIEW.md`。

本记录证明构建、迁移、真实后端和浏览器环境准备成功；逐页实际点击结果及 Canvas 逐请求计费结果由对应后续证据记录。

## 测试角色、初始化与私有流程

`/__qa/session` 通过固定枚举提供 root/member/agent/mfa 四种隔离账户。服务端验证 fixture 的 synthetic 标记、固定 ID 与固定用户名后，调用真实 `/api/user/login`；MFA 账户继续调用真实 `/api/user/login/verify`。只将应用签发的 Refresh Cookie 和会话提示 Cookie 原样交给浏览器，随后整页进入概览，由原应用执行真实 `/api/user/auth/refresh`。HTML、URL 与公开 JSONL 不包含密码、TOTP secret、access token 或 refresh token。角色 POST 必须来自同源，支持精确配置 `QA_BROWSER_PUBLIC_URL` 适配预览代理。

`20261208T032114Z-qlp4ghy9/summary.json` 记录了该 Cookie→refresh→本人资料与 Canvas 设置鉴权链路成功，跨 Origin POST 为 403，未知角色为 400；Canvas health 为 200，独立 setup 实例 ready 为 200 且尚未初始化。`qa-session-bootstrap.jsonl` 明确标注 API 登录完成、密码表单输入和提交尚未通过此流程执行。OTP 对话框需要原 SPA 内存中的 challenge，303 导航不会伪造该状态；MFA API 与 OTP 表单交互分别记录。

初始化实例使用独立 `speed_canvas_setup` 数据库和 Redis DB 2。QA POST 设置仅用于测试路由的 Cookie 后，页面与 API 都进入真实 4302 实例；选择任一测试角色或“返回主站实例”会恢复 4300。密码恢复和公开付款入口使用两组有效的一次性恢复记录和合成订单；收银台是本地上游展示页，接受真实页面提交的 POST，并不产生支付成功通知。

使用 `--refresh-build` 或环境变量 `QA_REFRESH_BUILD=1` 可以保留已准备的数据并重新嵌入最新生产前端，新的摘要重新记录应用与 seeder hash。逐页打开产生的真实会话刷新较密集，因此 QA 进程采用配置项将 critical/search 限额设为每 60 秒 5000 次、web/API 限额为每 60 秒 20000 次；应用仍经过原有的限流与鉴权中间件。

## 图片 fixture 表达式修正

首次 Canvas 图片联调发现测试数据的 `fixed()` 分支层级无效。seed 源码已将图片表达式调整为 `tier("qa", fixed(0.01)) * image_count`，修正后 seeder 使用相同 Go 1.27.4 与 `GOMAXPROCS=2`、`go build -p 1` 独立构建成功；新二进制 SHA256 为 `624280d2ab092e2b3789a17f4fb9777e7b3c480a11fd01180368811112da2f02`。详细命令、时间与源码 hash 保存在 `seed-image-fixture-fixed.json`。

本轮已准备的 seed 二进制及历史构建记录保留原 hash；正在运行的隔离数据库通过真实管理员配置 API 修正该测试值，后续 fresh 运行使用修正后的 seed 源码。Canvas 协议证据保留首次无效 fixture 请求，随后重新执行图片计费验收。
