# im.23：Canvas Studio 独立分站接入

## 固定来源

| 项目 | 来源 |
| --- | --- |
| 开发分支 | `feat/speed-canvas-integration-20261208` |
| 开发基线 | `loufilk/new-api@9cc84b106bcc01cad5e029861af9a79fd24d934f` |
| 应用版本 | `v1.0.0-rc.51.chuanapi.im.23` |
| 官方审查基线 | `QuantumNous/new-api@6e40d9a639ff048ac4e0ac6634b724a8c16215cb` |
| PR #7 协议参考 | `loufilk/new-api@578b4f68c21f4229bf68bacac4d2c60817151ecf` |
| 分站协议核对 | `JerryMouseZ/canvas-studio@f45b663b691dec819b32b8b990b51386fac42f18` |

官方逐提交取舍见 [26 项比较](upstream-speed-canvas-review-20261208.md)。本版本继续使用速度计费、轻量输入估算、最多 131072 个预计输出 token，以及原请求实际输出上限。新增关联配置不参与模型请求的计费或转发决策。

## 账户与钱包如何连接

Canvas Studio 独立部署站点、Node 服务、PostgreSQL 和媒体存储。用户从分站进入主站，完成登录并点击一次授权；主站签发短时一次性授权码，分站服务端使用共享密钥兑换该用户的专用 API Key。分站加密保存这个 Key，后续模型调用通过主站普通 relay，费用记入原 NewAPI 用户的钱包或该用户现有计费来源。

分站数据库保存自己的用户映射、登录会话、画布相关资料和媒体索引；它不连接主站账务数据库。用户不需要复制个人 Key，也不需要向分站单独充值。

| 入口 | 调用方 | 用途 |
| --- | --- | --- |
| `/canvas-link` | 主站浏览器 | 显示授权确认 |
| `GET /api/user/auth/canvas-link/config` | 主站浏览器会话 | 读取当前用户是否可进入分站 |
| `POST /api/user/auth/canvas-link/authorize` | 主站浏览器会话 | 生成一次性授权码 |
| `POST /api/canvas-link/exchange` | 分站服务端 | 兑换用户身份与专用 Key |
| `/relay/v1/*`、`/relay/v1beta/*`、`/relay/api/v3/*` | 分站浏览器至分站服务端 | 服务端携带用户 Key 调用 NewAPI |
| `/system-settings/auth/canvas` | 主站超级管理员 | 管理分站接入 |

关联码绑定精确回调地址、授权用户、授权时的账号版本与会话；兑换执行一次性消费，并在复用或创建 Key 时重新校验身份。浏览器会话、PAT 和模型 Key 各用现有鉴权入口。分站自身使用独立的 HttpOnly / Secure / SameSite Cookie 和 state 校验。

## 后台设置

打开 **系统设置 → 身份验证 → 画布分站**。页面使用独立配置 API，不读取全量系统设置。

1. 填写正式分站地址，例如 `https://canvas.example.com`。
2. 页面默认生成 `https://canvas.example.com/api/auth/callback`。需要额外正式回调时再打开高级设置，逐项填写完整地址。
3. 生成共享密钥，复制到分站的 `CANVAS_LINK_SECRET`。后台只保存摘要；生成后的原文只显示这一次。
4. 设置允许关联的用户组；留空表示所有已登录用户。专用 Key 默认名为 `Canvas Studio`，便于与分站现有错误提示一致。
5. 分站部署完成后开启接入，保存并检查状态。

页面保存成功后会通过现有配置通知与版本巡检传播到其他节点。环境变量 `CANVAS_LINK_*` 仍可用于已有部署，后台保存的配置优先。跨节点并发写入发生冲突时，重新读取最新配置后再保存。

关闭“允许新的账户关联”会阻止新的授权与兑换。已签发的 Key 继续遵循普通令牌状态；要停止现有分站调用，在 API Keys 中禁用或删除相应 Key。限制用户组也作用于新关联，不自动删除用户已有令牌。

轮换时可暂留上一把密钥：先生成新密钥，更新分站并验证关联，再移除旧密钥。不要再次生成新值来代替“移除旧值”；使用页面对应操作保留正在部署的当前密钥。

## 分站部署变量

使用 Canvas Studio 自带的 `deploy/Dockerfile`、`deploy/docker-compose.yml` 和 `deploy/Caddyfile`。在分站项目的 `deploy/.env` 填写实际值。

| 变量 | 填写方式 |
| --- | --- |
| `STUDIO_DOMAIN` | 分站域名，如 `canvas.example.com` |
| `STUDIO_PUBLIC_URL` | 正式 HTTPS 地址，与主站管理页一致 |
| `NEWAPI_PUBLIC_URL` | 用户浏览器能访问的主站地址 |
| `NEWAPI_INTERNAL_URL` | 分站服务端访问主站的地址；留空沿用公开地址 |
| `CANVAS_LINK_SECRET` | 主站后台刚生成的共享密钥 |
| `STUDIO_DATABASE_URL` | 分站自己的 PostgreSQL 连接串 |
| `POSTGRES_PASSWORD` | 分站 PostgreSQL 密码 |
| `STUDIO_KEY_ENCRYPTION_KEY` | 独立生成的 32 字节随机值，base64 编码；用于保存用户 Key |
| `STUDIO_ADMIN_USER_IDS` | 需要分站管理权限的主站用户 ID，逗号分隔 |
| `STUDIO_S3_*` | 分站私有 S3/R2 存储连接与凭据，填写仓库示例中的完整一组 |

`STUDIO_KEY_ENCRYPTION_KEY` 与共享密钥用途不同，应分别生成并备份。生产环境保持 `STUDIO_DEV_API_KEY` 为空。若只配置账户与模型转发、未配置 S3/R2，素材和模板上传无法使用；生图分站正式提供这些功能前需要完成存储配置。

不需要把分站加入主站 `CONSOLE_CORS_ALLOW_ORIGINS` 或 `SESSION_COOKIE_TRUSTED_URL`。登录通过跳转完成，模型调用由分站服务端转发。主站反向代理需把 `/canvas-link` 送往控制台前端，并把 `/api/canvas-link/exchange` 送往拥有 admin 路由的进程；本仓库 Caddy 路由已包含该页面。

分站 Caddy 保留 `/relay/*` 的 `flush_interval -1`，以便流式内容及时到达浏览器。不要在该路径加入响应缓冲。

## 主站升级顺序

从当前速度开发基线升级时，新增主库表为 `canvas_link_codes`、`canvas_link_bindings`；不会搬动已有钱包、Key 或用量记录。通过同一候选构建执行迁移后再以运行账号启动。新表主键没有新 sequence；已有 `tokens` 创建权限仍按现行配置保留。

DML 角色示例（将角色替换为实际名称）：

```sql
GRANT SELECT, INSERT, UPDATE, DELETE
ON TABLE canvas_link_codes, canvas_link_bindings
TO newapi_runtime;
```

按已有速度分支流程停止接新请求、排空旧在途与待结算队列，再迁移和启动；分角色运行时，Canvas 管理与账户关联路由属于 admin，模型转发仍属于 gateway。完整的镜像身份与维护窗口步骤见 [CORE 发布流程](core-im21-safe-rollout.md)。

如果生产仍运行早于速度分支的构建，需要先执行 [速度分支升级核对](soleapi-speed-review-20261208.md) 的旧结算与队列检查，不能仅凭新增两张 Canvas 表判断整次计费升级完成。

本轮隔离验收结果与截图保存于 `ops/qa/speed-canvas-integration/`。正式发布时固定最终源码 SHA 与镜像 digest，并在正式域名验证一次“主站登录 → 明确授权 → 分站进入 → 生图 → 主站同账户用量记录”。

## 账号修复依据

本轮选择性移植精确邮箱匹配、按存储邮箱投递和失败撤销；保留已有数据库 auth flow 原子消费、账号及邮箱版本绑定、密码重置后的会话撤销。采用 OWASP ASVS **5.0.0** 与以下官方指导核对相关控制：

- [Authentication Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html)
- [Session Management Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)
- [Forgot Password Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Forgot_Password_Cheat_Sheet.html)
- [OAuth2 Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/OAuth2_Cheat_Sheet.html)

测试覆盖会话/账号撤销、过期、单次兑换、错误回调、错误共享密钥、PAT/Origin 边界、轮换与配置冲突、密码恢复投递失败和并发消费；逐项执行结果以 QA 记录为准。
