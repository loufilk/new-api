# 不停机后台切换计费模式

本版本增加按账户交接的 `strict` / `speed_first` 后台切换。兼容节点持续接单；一个账户仍有旧请求、异步任务或待落账责任时，该账户的新请求继续采用原模式。后台确认旧责任已经处理完后，才原子切换该账户的模式和代次。

入口：**系统设置 → 计费与支付 → 速度计费 → 计费模式**。

## 使用方式

1. 完成下文的一次兼容部署，使所有参与节点具备双模式运行能力。
2. 超级管理员在面板选择目标模式并保存。服务端通过 `expected_revision` 防止覆盖另一个管理员刚提交的变更。
3. 面板分别显示目标配置、节点收到的版本，以及账户当前采用的模式。保存成功表示目标已提交；节点和账户实际完成后才显示已应用。
4. 等待中的账户继续按原模式接单。面板显示在途请求、待结算费用、待处理任务等原因，并列出最多 20 个账户样本。可以再次选择原模式取消尚未完成的交接，或发起反向切换。

持续繁忙、始终没有安全交接点的账户会继续留在原模式。常规模式变更不重启 gateway、不关闭现有流和 WebSocket、不停止旧模式消费者。空闲账户交接时，新准入可以短暂等待，单次等待上限 1.5 秒；依赖异常或交接超过期限时返回 `503 billing_mode_unavailable` 和 `Retry-After: 1`，不会用未经确认的另一套模式接单。

## 一次兼容部署

热切换能力默认关闭。启用时所有进程使用以下共同配置；这三项需要与后面的托管迁移/服务配置一起使用：

```dotenv
BILLING_MODE=strict
BILLING_HOT_SWITCH_ENABLED=true
CORE_IM21_ROLLOUT_MODE=active
```

`BILLING_MODE` 保持启动基线；后台目标保存在 PostgreSQL，不通过修改该环境变量切换。重启节点时重新加载持久化目标和账户代次。

`CORE_IM21_ROLLOUT_MODE=active` 要求显式托管启动。先用将要运行的同一可执行文件执行一次迁移：

```dotenv
NEWAPI_PROCESS_ROLE=combined
NODE_TYPE=master
CORE_IM21_MIGRATION_MODE=migrate
CORE_IM21_RELEASE_ID=<本次发布唯一的32位小写十六进制ID>
SQL_DSN=<主库PostgreSQL URL>
```

迁移阶段不设置 `NEWAPI_PROCESS_PROFILE`。独立日志库另配 `LOG_SQL_DSN`，共用主库时不设置。迁移成功后，所有服务实例改用 `CORE_IM21_MIGRATION_MODE=serve`，保留相同可执行文件、数据库组合及 release ID。现有 combined 部署继续使用 combined；已有分角色部署使用 `NEWAPI_PROCESS_PROFILE=core-v1` 和 `NEWAPI_PROCESS_ROLE=gateway|admin|worker`。详见 [进程角色启动合同](core-process-roles.md)。`speed-v1` 的原启动合同继续保留给固定 speed 部署。

本功能使用 PostgreSQL 主库和共享 Redis。严格模式和速度模式的消费者、恢复处理及速度日志 writer 在接收请求前准备完成。新增表只有 `billing_mode_accounts` 和 `billing_mode_redis_fences`；已有 speed receipt/usage 表也必须完整。热切换部署的 DDL 由独立 migrate 进程执行，后台切换接口不执行 DDL。

从普通 strict 部署启用的顺序：

1. 使用新版本的同一可执行文件、共同配置及 `CORE_IM21_MIGRATION_MODE=migrate` 完成增量 schema 迁移。保留现有账务、任务、队列和流水。
2. 滚动启动兼容节点，仍以 strict 接单。每个新实例使用独立 `NODE_NAME`，不能覆盖仍在处理旧连接的实例登记。
3. 将旧实例移出新请求分配，保留其已有连接及结算能力，等待旧进程自然完成退出。兼容 strict 节点继续承接新请求。
4. 确认旧进程已经退出后，通过现有节点管理功能显式删除其失联登记。心跳过期本身不能证明旧进程已退出；仍登记的旧版、离线或未就绪节点会阻止新交接。
5. 面板确认所有登记节点在线、支持本协议并已确认当前配置，且至少有一个 gateway 和一个结算 worker 后，提交目标模式。

首次启用时，旧 speed Stream、PEL 和死信必须先由原兼容消费者处理完；尚未纳入协议的速度事件不能被视为零责任。已有 funded lane 或 account admission epoch 的部署先完成原有资格化交接；启用热切换不能绕过这些旧围栏。`BILLING_FUNDED_LANE_CONFIG_JSON` / `BILLING_ACCOUNT_ADMISSION_CONFIG_JSON` 与本功能的普通钱包、订阅运行方式互斥。

首次滚动升级需要在入口层保留旧连接。当前应用的进程关闭流程会主动关闭 WebSocket，因此应先停止旧实例的新准入、等待长连接完成，再发送退出信号。Caddy 默认在配置卸载时关闭 WebSocket，需按实际负载均衡方式安排连接保留；日常计费模式热切换不修改代理配置。参考 [Caddy reverse_proxy](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy) 和 [Go HTTP Shutdown](https://pkg.go.dev/net/http#Server.Shutdown)。

## 账户交接协议

| 环节 | 行为 |
| --- | --- |
| 请求入口 | 服务端认证后、报价和上游派发前取得账户模式与代次，固定到请求上下文；客户端参数不能选择模式 |
| 已有请求 | 报价、预估、结算、退款、违规费和统计沿用原模式；WebSocket 内部调用和异常恢复保留原责任 |
| 忙账户 | 不关闭原准入；新请求继续原模式，后台再次检查 |
| 空闲账户 | Redis 原子确认无请求及待落账事件后，短暂关闭该账户准入；PG 检查旧 finalization、退款、任务、MJ 和保留资金责任 |
| 提交代次 | 先提交 PG 新代次，再发布 Redis 新模式；发布中断时按已提交代次恢复，不回滚账务或猜测旧状态 |
| 资金来源 | 原请求、任务保留原钱包来源、Key、订阅周期和幂等身份，不把旧 strict 账改造成新的 speed 事件 |
| 统计 | 请求及持久化任务明确携带原计费模式，legacy 用量和 speed 用量分别写入，合并读取时不会因模式变化双算或漏算 |

暖请求的账户准入使用一次 Redis Lua 注册，完成时释放；不新增每请求 PG 全局锁。首次账户登记、交接核验和控制配置使用 PG。账户代次变化会先使本节点旧余额缓存失效，再允许新代次请求读取余额。

控制面配置与同步 revision 在同一个 PG 事务中提交。后台读取 PG 权威目标并阻止旧 revision 覆盖已应用的新代次。每个登记节点须显式确认协议能力、运行资源和当前配置；缺失新 topic 的旧节点不会被统计成就绪。

## 异常与恢复

账户准入记录和待结算事件不使用 TTL。请求崩溃、退款回执不明或上游已执行但结算交接失败，会保留责任并在面板显示等待/核对原因，不能通过冻结到期或删除记录强制完成切换。

speed 事件在入队前登记责任，PG 事务成功后才释放。PG 已落账但 Redis 释放回执丢失时，后台按事件 ID 和原 payload 指纹核对 receipt 后释放残留责任，重放仍由原事件去重。目标切回 strict 后，旧 speed 消费者和任务补差能力继续运行。

共享 Redis 是热切换准入的必要依赖。每次 Lua 准入同时检查实际 Redis `run_id`；已有 PG 登记而 Redis hash 缺失、身份改变或 Redis 恢复旧快照时，系统拒绝把它重建为空账户。Redis 重启/更换主节点需要原责任核对和重新资格化；该状态与单个账户仍在处理中分别展示。原固定 speed 模式的 Redis 故障放行行为不适用于启用了热切换协议的账户准入。

已经建立热切换账户或 Redis fence 后，关闭 `BILLING_HOT_SWITCH_ENABLED` 会被启动检查拒绝。回到严格计费应在后台选择 strict，继续保留双模式镜像、表和消费者。不能用旧镜像、清 Redis、删除 gate/fence 表或覆盖备份来完成回退。

## 管理 API 与权限

- `GET /api/billing/speed/mode`：超级管理员读取目标、节点确认及账户交接进度；PAT 需要 `billing:read`。
- `PUT /api/billing/speed/mode`：超级管理员提交 `{ "target_mode": "speed_first", "expected_revision": 0 }`；PAT 另需 `billing:write`，沿用管理员写审计和限流。
- 普通 options 更新拒绝写入内部 `billing_mode_control`，避免绕过 revision、集群资格和同步事务。
- 更新接口要求 JSON、限制请求大小、拒绝未知字段及 cross-site 请求。模式不从用户请求头、query 或模型请求体读取。

鉴权接线审查参考 [OWASP ASVS 5.0.0](https://asvs.owasp.org/)、[Authentication Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html) 和 [Session Management Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)：保留服务端会话/PAT 校验和角色/scope 限制、不给请求参数赋予计费权限，审计不记录可用凭据。本次针对新增入口做定向验证，记录见下方报告。

## 验证记录

本次隔离验证使用 PostgreSQL 18.6、Redis 8.8.0 和 Go 1.27.4，涵盖账户并发交接、旧财务责任、配置 CAS、节点确认、日志统计、任务/WebSocket 异常及新增表 fresh/upgrade/重复迁移。最新命令、通过结果及构建记录集中在 [验收报告](../qa/billing-hot-switch/RESULTS.md)。
