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

官方逐提交取舍见 [26 项比较](upstream-speed-canvas-review-20261208.md)。本版本继续使用速度计费、轻量输入估算、最多 131072 个预计输出 token，以及原请求实际输出上限。画布专用分组按实际选中的分组和会员分组倍率正常计费。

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
4. 「允许接入的账户分组」按主站账户的 `user.group` 匹配，留空允许所有账户分组。该名单同时控制新账户关联和已有会员通过画布使用专用分组的权限。模型调用按实际选中的分组计费。专用 Key 默认名为 `Canvas Studio`。
5. 分站部署完成后开启接入，保存并检查状态。

页面保存成功后会通过现有配置通知与版本巡检传播到其他节点。环境变量 `CANVAS_LINK_*` 仍可用于已有部署，后台保存的配置优先。跨节点并发写入发生冲突时，重新读取最新配置后再保存。

关闭「启用账户关联和画布专用分组」并保存后，主站停止新的授权和兑换，已有会员的新请求也不再通过画布获得专用分组权限。已配置的专用分组名单会保留。此开关不会撤销已签发的 Key，会员仍可用有效的 Key 调用原本有权使用的模型、查询已提交的任务并下载成片。要停用某把 Key，请在「API 密钥」中禁用或删除它。

首次关联创建的专用 Key 使用现有智能路由，跟随该用户当前可选分组和主站定价规则；重复关联复用原 Key。已禁用、过期或耗尽的绑定 Key 会明确报错，不会通过重新关联绕过限制另发一把。删除该 Key 后重新关联可以创建新 Key，仍受账户令牌数量限制。

### 文本 Key

同一页面的「文本 API Key」卡片控制第二把专用 Key，供分站 Agent 和文本功能使用：

| 设置 | 默认值 | 说明 |
| --- | --- | --- |
| 同时创建文本 Key | 开启 | 关闭并保存时删除所有已签发的文本 Key，之后不再签发；重新开启后成员下次兑换时新建 |
| 文本 Key 名称 | `万川画布·文本` | 最多 50 个字符，不能与专用 Key 名称相同 |
| 文本模型 | `claude-opus-5-5`、`gpt-6.2-sol`、`gemini-4-argon`、`deepseek-v4-pro` | 一行一个，去空格去重，最多 50 个，每个不超过 128 字节，不能含逗号；开启时不能为空。保存时拒绝图片生成模型名，以及模型目录显示为图片、视频、向量、重排或没有对话端点、输出不含文本的模型；目录里还没有的名称允许保存 |

兑换时先处理原专用 Key，再处理文本 Key。文本 Key 同样使用智能路由（`group` 为空，跟随成员可选的公开分组）、无限额度，并开启「可用模型限制」，限制为当时的文本模型名单。费用与普通 Key 一样记入同一账户钱包，计费逻辑没有改动。绑定记录在 `canvas_link_text_bindings`，与原绑定表分开，旧版本程序会忽略它。

- 已关联的成员在下一次兑换时补建文本 Key。分站只在登录或重新关联时兑换，已登录的成员需要等分站会话过期或重新关联才会拿到。
- 修改文本模型名单只影响之后新建的文本 Key。已签发的 Key 保留原有模型限制，成员也可以在「API 密钥」中自行修改。兑换响应中的 `models` 是当前名单里这把 Key 的限制仍允许的模型（按转发鉴权同样的匹配规则；成员关闭限制时就是当前名单），成员修改限制只能让列表变少，不能把名单外的模型加进画布的「文本」分组。
- 文本 Key 被删除后，下一次兑换会重建并更新绑定。被禁用、过期或耗尽时不重建，也不影响兑换，只是不返回文本 Key。
- 文本 Key 因令牌数量上限、绑定写入失败等原因无法签发时，兑换仍然成功并返回原专用 Key；服务端日志和 `canvas_link.exchange` 审计记录 `text_failure_code`，不含 Key。
- 两步之间如果成员退出登录、账号版本变化或被移出允许的分组，整次兑换失败，两把 Key 都不返回。已在第一步提交的专用 Key 仍保持绑定，下次关联复用。
- 关闭「同时创建文本 Key」并保存时，主站删除 `canvas_link_text_bindings` 中仍存在的全部文本 Key（与成员在「API 密钥」中删除相同，删除后立即不能再鉴权），专用 Key 不受影响。仍有请求在结算的 Key 会被主站拒绝删除，此时设置照常保存，响应带 `text_tokens_pending_revocation`，页面提示部分 Key 暂未删除；在关闭状态下再次保存会重试。配置审计记录 `text_tokens_revoked` 与 `text_tokens_revoke_failed`。
- 配置保存和文本 Key 签发使用同一数据库事务锁，包括首次从环境配置切换到数据库配置。先提交的签发会被随后的关闭操作纳入撤销范围；关闭先提交时，签发事务会读到关闭状态。签发使用主库保存的名称与模型名单，并用同一份名单生成兑换响应。
- 新建文本 Key 写入审计 `canvas_link.text_token.create`（参数 `token_id`），兑换审计增加 `text_token_id`。配置审计增加 `text_token_enabled` 与 `text_models_count`。 关闭时的删除见上一条。

兑换响应在原 `user`、`token` 之外可选增加：

```json
"text_token": {"id": 0, "name": "万川画布·文本", "key": "sk-…", "models": ["claude-opus-5-5"]}
```

功能关闭或文本 Key 不可用时没有这个字段。旧版分站会忽略它；新版分站对接旧版主站时按没有文本 Key 处理。

按 OWASP ASVS **5.0.0** 核对的控制：V7（会话）——两步都在会话行锁下重新校验会话与账号版本，退出登录先于任何 Key 返回；V8（授权）——两步都重新检查分组准入；V16（安全日志）——审计和服务端日志不含 Key，驱动错误中的 Key 被替换为 `[redacted]`，签发走静默 SQL 日志。

轮换时可暂留上一把密钥：先生成新密钥，更新分站并验证关联，再移除旧密钥。不要再次生成新值来代替“移除旧值”；使用页面对应操作保留正在部署的当前密钥。

## 分站部署变量

使用 Canvas Studio 自带的 `deploy/Dockerfile`、`deploy/docker-compose.yml` 和 `deploy/Caddyfile`。在分站项目的 `deploy/.env` 填写实际值。

| 变量 | 填写方式 |
| --- | --- |
| `STUDIO_DOMAIN` | 分站域名，如 `canvas.example.com`，不含协议、端口和路径 |
| `STUDIO_PUBLIC_URL` | 分站正式 HTTPS 来源，如 `https://canvas.example.com`；与主站管理页一致，不加末尾斜杠或子路径 |
| `NEWAPI_PUBLIC_URL` | 用户浏览器能访问的主站来源，如 `https://chuanapi.com`；不加 `/v1`、`/console` 或其他路径 |
| `NEWAPI_INTERNAL_URL` | 分站容器访问主站的共同入口；留空沿用公开地址。该入口必须同时路由兑换接口、`/v1/models` 和实际模型接口 |
| `CANVAS_LINK_SECRET` | 主站后台刚生成的共享密钥 |
| `POSTGRES_DB`、`POSTGRES_USER` | 自带 Compose 的分站数据库名和账户；示例均为 `studio` |
| `POSTGRES_PASSWORD` | 分站 PostgreSQL 密码；与连接串中的密码保持一致 |
| `STUDIO_DATABASE_URL` | 自带 Compose 使用 `postgres://studio:实际密码@postgres:5432/studio`；主机名 `postgres` 是 Compose 服务名，用户名与库名跟随前两项 |
| `STUDIO_KEY_ENCRYPTION_KEY` | 独立生成的 32 字节随机值，base64 编码；用于保存用户 Key |
| `STUDIO_ADMIN_USER_IDS` | 额外指定分站管理员的主站用户 ID，逗号分隔；主站管理员及以上角色关联后本身已有分站管理权限 |
| `STUDIO_S3_ENDPOINT` | S3/R2 API 端点；预签名上传由浏览器访问该端点，参考素材也需能被模型供应商读取 |
| `STUDIO_S3_REGION` | 存储区域；R2 填 `auto` |
| `STUDIO_S3_BUCKET` | 私有桶名称 |
| `STUDIO_S3_ACCESS_KEY`、`STUDIO_S3_SECRET_KEY` | 该桶对应的服务端读、写、删除凭据 |
| `STUDIO_S3_PREFIX` | 对象前缀，原版默认 `canvas`；权限与生命周期规则使用相同前缀 |
| `STUDIO_S3_FORCE_PATH_STYLE` | 默认 `false`；需要路径式寻址的存储（如对应 MinIO 配置）设为 `true` |

`STUDIO_KEY_ENCRYPTION_KEY` 与共享密钥用途不同，应分别生成并备份；恢复分站数据库时保留原加密密钥。生产环境保持 `STUDIO_DEV_API_KEY` 为空。五个 S3 连接变量（端点、区域、桶、Access Key、Secret Key）必须全部填写或全部留空；部分填写会拒绝启动，全部留空时素材和模板上传返回 `STUDIO_STORAGE_ERROR`。

管理页的「画布专用分组」（`canvas_groups`）每行填写一个已配置倍率的专属分组。持有该分组个人授权的会员仍可直接使用其中的模型。先将所有网关升级至本版本，再启用画布服务端发送请求头。服务端通过 HTTPS 调用网关时（含模型列表、视频提交及查询），同时携带会员智能路由 Key 和 `X-Canvas-Link-Proof`。该值按 Key 派生：以共享密钥的 SHA-256 为密钥，对 `canvas-only-groups/v1:` 加上去掉 `sk-` 前缀的 Key 计算 HMAC-SHA256，再做无填充 base64url 编码。轮换期间两个有效槽位均可验证。原始共享密钥只发给兑换接口，模型请求不再携带；证明泄露时只能配合它对应的那一个 Key 使用，也不能用于兑换。证明以存储的密钥摘要为 HMAC 密钥，因此能读取 `CanvasLinkConfigSecret` 选项的人可以为自己的 Key 伪造证明，按正常价格使用画布专用分组；这一取舍已接受，数据库与备份的访问控制照旧。网关在认证入口移除 `X-Canvas-Link-Proof` 和 `X-Canvas-Link-Secret`，转发与透传规则也不会把它们发往上游；证明有效且会员分组获准时才追加候选分组。

- 在本版本节点上执行的分组改名，会在同一事务中改写此列表和「允许的会员分组」，各节点随新的分组设置一起生效。被改名的分组在这两个列表中、且新名称超出画布配置的长度上限（128 字节）时，改名会被拒绝。删除分组不会移除条目：之后若新建同名的专属分组，或把另一个专属分组改名为该名称，画布将可通过原条目访问它，删除分组时应同时从列表中移除。
- 新增条目在保存提交时按数据库中已提交的分组设置校验（需有倍率且为专属分组），不以当前节点尚未同步的设置为准。保存需要与分组改名、分组目录修改和 Key 签发串行；等待超过 5 秒时保存返回 503 `CANVAS_LINK_CONFIG_BUSY`，配置不变，稍后重试即可。等待期间，该节点上需要应用新分组设置的请求会一并等待，因此不要在分组改名进行中反复重试保存。
- 移除条目、关闭分站接入或停用旧密钥后，保存所在的节点立即拒绝新请求，其余节点通常在 3 秒内同步；同步任务写入失败时最长等待一个 `SYNC_FREQUENCY`（默认 60 秒）。此前已通过认证的请求会执行完。
- 滚动升级或回滚期间，不要在旧版本节点上保存画布分站设置或执行分组改名：旧版本不认识 `canvas_groups`，保存会清空此列表；旧版本的改名也不会改写此列表和「允许的会员分组」。出现这两种情况时在新版本节点上重新填写。
- 画布通过 `POST /v1/videos` 提交视频。画布专用分组里的视频渠道必须由已启用的任务插件承接该模型：插件声明了该模型，或渠道的模型映射把它映射到插件声明的模型。否则提交返回 `invalid api platform: <渠道类型编号>`；OpenAI 类型渠道会落到 `sora` 插件，该插件停用时返回 `task plugin "sora" is disabled on this gateway`。`dola2.0`、`dola2.5` 使用上传型插件 `dola-video`（[安装说明](../task-plugins/dola-video/README.md)），在视频渠道的「上游任务插件」中选择它。这两个模型的价格不能用 `fixed()` 表达式，否则提交返回 400 `model_price_error`；改用按次价格，或给「Dola Video」单独设价。
- 画布专用分组中不要放置 Midjourney 渠道。旧版后续操作只检查任务归属，随后复用原渠道。使用严格渠道亲和性的聊天模型也应放在其他分组。
- 关闭画布服务端的证明请求头不影响在途任务：状态查询和成片下载只按任务归属和原渠道处理，不检查证明，任务照常完成。关闭后新的请求不再进入画布专用分组。

不需要把分站加入主站 `CONSOLE_CORS_ALLOW_ORIGINS` 或 `SESSION_COOKIE_TRUSTED_URL`。登录通过跳转完成，模型调用由分站服务端转发。主站反向代理按下表分流；分角色部署时，`NEWAPI_INTERNAL_URL` 应指向能执行这些分流的共同入口，不能只指向 gateway 或 admin 单一进程。容器中的 `127.0.0.1` 指向该容器自身，不能用它代替另一台主机或宿主机的主站地址。

| 主站路径 | 目标与要求 |
| --- | --- |
| `/canvas-link` | NewAPI 控制台前端，保留原查询参数 |
| `/api/user/auth/canvas-link/*`、`/api/option/canvas-link*` | admin 路由所属进程，保留现有浏览器会话鉴权与来源检查 |
| `/api/canvas-link/exchange` | admin 路由所属进程，允许分站服务端请求到达并保留 `X-Canvas-Link-Secret` 请求头 |
| `/v1/models`、`/v1/*`、`/v1beta/*`、使用中的 `/api/v3/*` | gateway；保留用户专用 Key 与流式转发行为 |
| 精确 `/console`、`/console/` | NewAPI Go 服务，再跳转至 `/dashboard/overview`；不要落入营销静态站的文件回退 |

本仓库 `ops/server/Caddyfile` 已包含 `/canvas-link`。`e3dfe9dd` 的 Go 返回入口虽已通过隔离联调，其 Caddy 白名单仍遗漏 `/console` 和 `/console/`；本次收尾补入这两个精确路径。部署时应发布包含该补丁的最终分支版本，并同步更新主站实际使用的反向代理配置。

分站 Caddy 保留 `/relay/*` 的 `flush_interval -1`，以便流式内容及时到达浏览器。不要在该路径加入响应缓冲。

## 首次独立部署命令

以下命令用于新分站目录。在部署主机准备好 Docker Engine、Compose v2 和支持 Dockerfile `1.20` 的 BuildKit；域名 DNS 指向该主机，原版 Caddy 使用公网 80/443。全部命令都从 Canvas 仓库根目录执行。

```bash
git clone https://github.com/JerryMouseZ/canvas-studio.git /opt/canvas-studio
cd /opt/canvas-studio
git checkout --detach f45b663b691dec819b32b8b990b51386fac42f18
git rev-parse HEAD
umask 077
cp deploy/.env.example deploy/.env
chmod 600 deploy/.env
```

填写上述变量后再继续。数据库密码可以用 `openssl rand -hex 24` 生成，避免连接串转义；使用其他密码时，连接串中的密码部分须做 URL 百分号编码，`POSTGRES_PASSWORD` 则保存原密码。加密密钥用 `openssl rand -base64 32` 生成；共享密钥使用主站后台生成的同一值。

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env config --quiet
docker compose -f deploy/docker-compose.yml --env-file deploy/.env build studio
docker image inspect canvas-studio:latest --format '{{.Id}}'
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d --wait postgres
docker compose -f deploy/docker-compose.yml --env-file deploy/.env run --rm --no-deps studio node dist/migrate.js
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d studio caddy
docker compose -f deploy/docker-compose.yml --env-file deploy/.env ps
docker compose -f deploy/docker-compose.yml --env-file deploy/.env logs --tail 100 studio caddy
curl -fsS https://canvas.example.com/healthz
curl -fsS https://canvas.example.com/readyz
```

将最后两条命令的域名替换为实际值。显式迁移命令成功后应出现 `migrations applied`；镜像默认启动命令也会先运行同一个 `node dist/migrate.js`，重复执行由迁移记录跳过，多个实例通过 PostgreSQL advisory lock 串行。分站迁移只连接 `STUDIO_DATABASE_URL`，与主站迁移分开执行。

Compose 的构建上下文是仓库根目录，镜像包含 `dist/`、`drizzle/` 和 `public/`，以非 root 的 `node` 用户运行；PostgreSQL 18 数据持久化到 `pgdata` 卷，数据库端口只在 Compose 网络内开放。原 Dockerfile 使用 Node 22，现有 QA 证据是在 Node 24.22.3 / pnpm 12.6.0 上完成的源码构建和双服务运行，因此部署记录还需保留上述容器构建结果与不可变 image ID；镜像推送到仓库后再记录对应 repo digest。

`/healthz` 确认进程存活，`/readyz` 确认分站数据库可用。主站关联、模型和对象存储按下方正式域名验收步骤分别检查。修改 `deploy/.env` 后使用以下命令重建容器以应用新环境变量：

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d --force-recreate studio
```

## 对象存储配置

使用私有桶，服务端凭据仅授予 `STUDIO_S3_PREFIX` 前缀下的 `GetObject`、`PutObject`、`DeleteObject`。上传先进入暂存对象，再由服务端核对并复制到正式键，因此凭据也必须允许读取复制源和写入复制目标。浏览器通过预签名地址直接访问存储，按实际分站 HTTPS 来源配置 CORS。

下面是 CORS 规则数组；存储控制台填写对应规则，使用 S3 `PutBucketCors` API 时将数组放入 `CORSRules` 字段。

```json
[
  {
    "AllowedOrigins": ["https://canvas.example.com"],
    "AllowedMethods": ["PUT", "GET", "HEAD"],
    "AllowedHeaders": ["Content-Type", "Range"],
    "ExposeHeaders": ["ETag", "Content-Length", "Content-Range"],
    "MaxAgeSeconds": 3600
  }
]
```

原版运行手册的生命周期兜底为：`canvas/assets/` 12 天、`canvas/refs/` 3 天、`canvas/staging/` 1 天，模板 `canvas/templates/` 不设到期；修改对象前缀时同步替换这些规则前缀。完整配置来源是固定 Canvas 提交中的 `deploy/.env.example`、`apps/studio-server/src/config.ts`、`apps/studio-server/src/storage/s3.ts` 和 `studio-docs/RUNBOOK.md`。

## 正式域名验收顺序

1. 按下一节完成主站迁移与新表授权，发布最终 NewAPI 构建和主站代理配置。在后台先保存完整分站配置，保持「启用账户关联和画布专用分组」关闭。
2. 完成分站数据库迁移、容器启动、HTTPS 与 `/readyz` 检查；配置私有桶和 CORS。
3. 主站后台将允许组设为要试用的账户所属组，开启并保存。浏览器从分站实际 `/api/auth/login` 发起，经过主站明确授权，再回到精确的 `/api/auth/callback`。确认主站与分站显示同一用户。
4. 用已配置模型完成一次生图，确认预览与创作历史；到主站消费日志按实际请求核对用户、模型和扣费，确认复用该用户的 Canvas 专用 Key。
5. 点击分站“返回控制台”，实际经过 `/console` 到达 `/dashboard/overview`，原主站会话仍有效。
6. 实际上传一个小素材，完成确认、读取和删除；有模板业务时，再验证模板包上传与读取。完成后按运营安排扩大允许关联的账户组。

本轮已完成的同源浏览器预览与双端口协议验收见 [QA 结果](../qa/speed-canvas-integration/README.md)；正式两域名下的这一组验收需记录实际域名、最终主站提交、Canvas 固定提交、容器 image ID 和请求结果。

## 主站升级顺序

从当前速度开发基线升级时，新增主库表为 `canvas_link_codes`、`canvas_link_bindings`，文本 Key 版本再增加 `canvas_link_text_bindings`；不会搬动已有钱包、Key 或用量记录。通过同一候选构建执行迁移后再以运行账号启动。新表主键没有新 sequence；已有 `tokens` 创建权限仍按现行配置保留。

DML 角色示例（将角色替换为实际名称）：

```sql
GRANT SELECT, INSERT, UPDATE, DELETE
ON TABLE canvas_link_codes, canvas_link_bindings, canvas_link_text_bindings
TO newapi_runtime;
```

文本 Key 默认开启：升级后成员下一次关联或重新登录画布时，主站就会为其多建一把文本 Key（占用一个令牌名额）。如果上线时还不想签发，先在新版本页面关闭「同时创建文本 Key」并保存，再开放分站登录。

已运行 im.24 的环境升级到文本 Key 版本时，只新增 `canvas_link_text_bindings`。用同一候选构建执行迁移（重复执行不会再改表），再给运行账号补授权，否则启动时的结构检查会以 `run CORE_IM21_MIGRATION_MODE=migrate` 报错：

```sql
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE canvas_link_text_bindings TO newapi_runtime;
```

回退到 im.24 时新表会被忽略，不需要删除。

按已有速度分支流程停止接新请求、排空旧在途与待结算队列，再迁移和启动；分角色运行时，Canvas 管理与账户关联路由属于 admin，模型转发仍属于 gateway。完整的镜像身份与维护窗口步骤见 [CORE 发布流程](core-im21-safe-rollout.md)。

如果生产仍运行早于速度分支的构建，需要先执行 [速度分支升级核对](soleapi-speed-review-20261208.md) 的旧结算与队列检查，不能仅凭新增两张 Canvas 表判断整次计费升级完成。

本轮隔离验收结果与截图保存于 `ops/qa/speed-canvas-integration/`。正式发布时固定最终源码 SHA、本地镜像 image ID 或已发布镜像 digest，并执行上面的正式域名验收。

## 账号修复依据

本轮选择性移植精确邮箱匹配、按存储邮箱投递和失败撤销；保留已有数据库 auth flow 原子消费、账号及邮箱版本绑定、密码重置后的会话撤销。采用 OWASP ASVS **5.0.0** 与以下官方指导核对相关控制：

- [Authentication Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html)
- [Session Management Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)
- [Forgot Password Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Forgot_Password_Cheat_Sheet.html)
- [OAuth2 Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/OAuth2_Cheat_Sheet.html)

测试覆盖会话/账号撤销、过期、单次兑换、错误回调、错误共享密钥、PAT/Origin 边界、轮换与配置冲突、密码恢复投递失败和并发消费；逐项执行结果以 QA 记录为准。
