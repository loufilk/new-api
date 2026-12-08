# 计费模式后台热切换验收

日期：2026-12-08（UTC）

版本：`v1.0.0-rc.51.chuanapi.im.24`

基线提交：`5ed0a9cb278fd3646105f25d4203d5617630cf59`

## 交付行为

新增默认关闭的 `BILLING_HOT_SWITCH_ENABLED`。启用后的兼容进程保留 strict 启动基线，持续运行两种计费所需的生产、结算、恢复与日志资源。超级管理员在后台提交持久化目标，账户在自己的旧责任结清后逐个交接；等待账户继续按原模式接受请求。已有请求、WebSocket 和持久化任务保留原计费身份。

后台明确区分目标配置、节点确认和账户实际进度。不同管理员的写入使用 revision CAS；单个账户的阻塞不禁止修改全局目标，无法确认共享准入状态时则拒绝切换。

启动和操作步骤见 [升级说明](../../upgrade/billing-hot-switch.md)。首次部署采用同一可执行文件的托管 `migrate/serve` 流程，并显式退休已退出的旧实例。日常后台切换无需全站排空或进程重启。持续繁忙账户会延后切换；Redis 身份丢失、未确认的请求责任需要原责任核对，不能按超时清除。

## 验证环境与结果

使用自有 loopback fixture：PostgreSQL **18.6**、Redis **8.8.0**、Go **1.27.4**、Bun **1.4.4**。主库和服务测试库相互隔离；完整进程验收另建独立主库及日志库。没有连接生产数据库。

| 范围 | 已验证合同 | 结果与证据 |
| --- | --- | --- |
| 账户交接 | 忙账户继续原模式、HTTP 完成后待落账事件仍阻止交接、双网关/双控制器并发、PG 提交后发布恢复、PG 回滚后重开原模式、旧 revision 不回退新代次、原任务/MJ 双凭证、unknown 及 Redis 身份/状态丢失 | 9 项定向合同通过；[gate-verification.json](results/gate-verification.json) |
| Schema | fresh、代表性旧表升级、重复迁移，保留既有责任与身份 | 纳入上述真实 PostgreSQL 9 项；不是 mock 数据库验证 |
| 原请求归属 | strict/speed 报价、预留、免费任务、违规费、消费日志和合并用量统计沿用原模式 | service-3 中 21 个顶层测试、62 个 RUN 节点通过；修复退款测试 fixture 后的精确重跑通过；[request-mode-verification.json](results/request-mode-verification.json) |
| WebSocket | 两个内部 recover 分支保留原责任；消息边界与忙写中关闭 | 4 项通过；[原始日志](results/request-mode-websocket-final.log) |
| 请求入口与生命周期 | 客户端不能选择计费模式；未就绪时在 handler 前拒绝；嵌套异常不能释放外层责任；strict 基线先准备 speed 日志 writer；既有进程 drain 合同 | 入口 3 项、日志 3 项、生命周期 13 项通过；[root-verification.json](results/root-verification.json) |
| 控制配置与鉴权 | PG CAS、目标及通知同事务回滚、显式能力及 revision ACK、失联登记阻断、缺 gateway/完整 worker 阻断、Root/PAT scope、非法请求在变更前拒绝 | 通过；[control-go-verification.json](results/control-go-verification.json) |
| 实际分角色组装 | 启动及路由均接受 imagegen/chuanapi/canvaslink；管理接口只归 admin；combined/slave 不宣称具备 strict 恢复 worker 能力 | 原角色及路由定向合同通过；[control-startup-review.json](results/control-startup-review.json) |
| Redis 消费准备 | 允许 gate Lua 但禁止 XGROUP 或 XREADGROUP 时拒绝启动；恢复授权后能启动；首读 PEL 事件保留并只落账一次 | 真实 Redis 定向验证通过；明细记入 gate 验证报告 |
| 前端交互 | 确认、保存、并发冲突、刷新、目标与实际进度、账户原因、原监控面板 | 17/17 通过；修改文件 lint 与格式通过；[control-frontend-final.json](results/control-frontend-final.json)、[最终文案检查](results/control-frontend-status-polish.json) |
| 完整 TypeScript | 强制重建两个项目，包含完整前端依赖与新增面板 | 通过，67.019 秒；[原始输出](results/z11-root-final-typescript.log) |
| 前端生产构建 | Rsbuild 完整生产产物 | 通过，15.490 秒；[原始输出](results/z12-root-frontend-build.log) |
| 最终完整 Go 构建 | 最终源码、完整前端资源，构建前后 4,928 个源码/配置文件摘要一致 | 通过，60.861 秒；[构建记录](results/root-verification.json) |
| 真实完整应用 | 同一二进制 fresh/repeat 双 PG 库迁移、正常初始化与登录、Root 后台正反切换且进程不重启、真实 HTTP CAS 冲突、重启恢复 revision、禁止关闭已安装 gate、状态接口无 ORM 映射错误 | 10/10 通过，15.720 秒；[application-verification.json](results/application-verification.json) |

## 主要命令

测试所需的 `TEST_MODEL_POSTGRES_DSN`、`TEST_SERVICE_POSTGRES_DSN`、`TEST_POSTGRES_DSN` 和 Redis DSN 均指向上述隔离 fixture。文件清单、实际参数、源码 SHA256 和原始日志索引保存在相应 JSON 中。

```sh
go test -p 1 -tags api_only '-ldflags=-s -w' -count=1 \
  -run '^TestBillingModeAccountPostgres' ./model

go test -p 1 -tags api_only '-ldflags=-s -w' -count=1 \
  -run '^(TestSpeedBillingHotSwitchStartup|TestSpeedBillingRedisPendingRecoveryAndDrain)' ./model

go test -p 1 -tags api_only -count=1 \
  -run '^TestBillingMode(UpdateRejectsInvalidRequestsBeforeMutation|AdmissionAllowsTargetCancellationWithBlockedAccounts)$' \
  -timeout=180s controller/speed_billing.go controller/speed_billing_test.go

# web/ 中执行
bun check -b --force --singleThreaded --builders 1 --extendedDiagnostics
bun run build

# 根模块，包含前端资源
go build -p 1 \
  -ldflags '-s -w -X github.com/QuantumNous/new-api/common.Version=v1.0.0-rc.51.chuanapi.im.24' \
  -o <owned-fixture>/new-api-hot-switch .

python3 ops/qa/billing-hot-switch/verify_application.py \
  --fixture-root <owned-fixture>
```

`verify_application.py` 只接受带本任务所有权标记的 loopback fixture。它创建独立测试数据库，通过正常初始化和登录取得测试会话，验证真实管理 API，不打印密码或访问凭据。

## 审查中修复的具体问题

- 请求结束时读取全局模式会改变日志和用量归属；现由入口快照、实际 session 或持久化任务决定。
- WebSocket 内部捕获异常会绕过外层 middleware 的责任标记；两个 recover 分支现先保留原责任。
- Redis 发布中断和 PG 回滚之间的账户准入必须恢复到可证明的代次；新增事务边界恢复及并发合同。
- 速度事件已入账但释放回执丢失时，以完整 receipt payload 指纹核对后清理，禁止凭事件 ID 猜测。
- 分角色路由清单遗漏已注册的 Canvas 扩展；现使用真实扩展 fixture 验证三个角色组装。
- combined/slave 缺少 strict 恢复职责，不能满足完整结算 worker 的条件；ACK 使用 shared 与 master 能力的共同判断。
- 仅启动消费 goroutine 不证明 Redis 消费命令可用；热切换 consumer 现先完成有界 XGROUP/XREADGROUP 首读，首读已有事件交回原处理链。
- 真实状态 API 扫描汇总 DTO 时，map/slice 展示字段产生 GORM 映射错误日志；现显式排除其 ORM 映射，保留 JSON 合同，并以真实账户汇总和完整应用验证。

## 运行记录说明

归档文本日志只规范了制表符、行尾空白和末尾空行；断言、消息、退出状态和测量值保持原样。原始输出与存储格式的 SHA256 对照见 [evidence-format.json](results/evidence-format.json)。

早期入口、任务和退款测试分别暴露缺少 i18n 初始化、任务 fixture 身份/通道元数据、退款子进程 fixture 白名单的问题；修复后相同合同已有通过结果。第一次新增 Canvas 路由断言遗漏浏览器接口前缀，按实际路由纠正后通过。

两次完整 TypeScript 尝试及 controller 整包尝试被环境资源限制终止；清理可再生缓存、串行执行后完整 TypeScript 和生产构建通过。controller 使用原生产 handler 与原测试文件的定向命令通过，整包尝试的失败记录仍保留。一次 model 链接因磁盘不足停止，移除调试符号后相同 9 项合同通过。记录不把未进入断言的尝试计为成功。

鉴权参考 [OWASP ASVS 5.0.0](https://asvs.owasp.org/)、[Authentication Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html) 和 [Session Management Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)。本次验证的控制是服务端角色和 PAT scope、会话校验链路、请求来源与输入边界、审计不含可用凭据，以及禁止用户请求参数改变计费引擎。
