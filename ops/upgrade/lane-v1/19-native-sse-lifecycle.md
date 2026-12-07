# 隔离原生 SSE 生命周期

新的入口在 `model/billing_lane_native_sse_v1.go`，只允许私有能力创建的
loopback 测试上游。普通服务的计费工厂、`billingLaneV1CredentialIntegration`
和所有数据库 seal 保持关闭；原 `PaidLaneV1DispatchAttempt.Send` 的完整 buffered
响应合同保持不变。

## 授权锁与响应归属

`startNativeSSE` 复用原来的 namespace → User → Key → control → owner → grant
锁序，以及当前授权、原始身份、代次、租约和最终字节检查。锁一直持有到原生
`http.Client.Do` 收到真实响应头，并且该数据库事务收到 COMMIT 确认。

确认后，私有 custody 接管**同一个** `http.Response.Body`。主体读取不再持有
namespace、User、Key 或 control 锁，因此另一条 lane 的预拨、关闭和归还可以推进。
Stop 可以在此时提交，原请求仍保留 `lane_dispatched_v1` 和在途金额；存在该请求时，
旧 grant 不能关闭或复用代次。

DB/响应头期限最多 30 秒，并受原租约、Key 到期时间和调用者取消约束。HTTP 请求
本身使用独立派生的原请求 context，主体期限最多 180 秒；只有成功停止全部短期限
取消钩子并确认原 context 仍有效，才能移交 custody。已获准的同一响应可以在旧租约
到期后完成，不会由此产生新的发送许可。原调用者取消、SQL 断线、提交确认不明都会
关闭原 body、返回空结果并保留原 owner，不重发或退款。

## 用量证据

请求必须是明文原生 Chat、`stream:true`、`stream_options.include_usage:true`，
原始字节必须匹配冻结 quote，输出上限和模型必须一致。隔离上游有独立的固定测试
合同：输入计费最多 2 token、输出受请求上限限制、没有其他费用；发送前通过既有
`paidlanebound.CheckHold` 再核对完整输入加输出预算。这个合同没有注册为真实供应商
验证器。

`internal/paidlanestream` 逐帧读取原始响应并计算完整原始字节摘要，要求同一
`id/model/created`、单 choice、`stop` 或 `length`、唯一且精确的终态 usage、`[DONE]`
以及最终 EOF。重复字段、冲突用量、缺帧、截断、工具或其他计费扩展均不能生成证据。
整条响应最多 2 MiB，单行和单事件有 64 KiB 边界。

SQL 19 只为原不可变 usage 表增加明确的 `native_openai_chat_sse_v1` 枚举。
公开 `Store.Observe` 继续固定 buffered kind。新 SSE kind 由私有 custody 在真实
读取完成后写入；settlement 按持久 kind 重新验证原 quote 和全部计量字段。
相同 token 数或摘要不能把 buffered 证据改称 SSE 重放。完整 used inventory 的
摘要已经包括 kind，混合 buffered/SSE cohort 仍逐笔核验后才能关闭。

## 隔离回归入口

- `internal/paidlanestream`：完整帧、原始摘要、重复/冲突/截断、请求预算形状。
- `TestBillingLaneV1NativeSSELifecyclePostgres`：实际 120 秒 loopback body；响应头前
  Stop 的真实 PostgreSQL 等锁图；响应头 ACK 后 Stop、同 User/Key 另一 lane 的预拨
  和归还；租约到期后原请求结算；混合 kind 关闭及下一代后的原关闭重放。
- 同组覆盖 headers/Observe/Settle 提交确认丢失、原 context 取消和实际 PG backend
  断开，均要求没有伪造 receipt、没有第二次发送、没有释放未知金额。
- 专用 TestMain 子进程分支只重开已限定的 fixture，不执行 AutoMigrate。旧进程在
  真实 HTTP 和 Observe 提交后被 SIGKILL；父进程等待实际退出，再由新 PID 按原 ID
  结算，后续进程重放验证同一不可变 event。重开对象/连接的用例另作区分。
- `TestBillingLaneV1FinalDispatchFencePostgres` 在另一套全新 PG fixture 上保留旧
  buffered callback 的锁范围和失败回归。

交付 SQL 19 既可应用在保留 buffered 历史的隔离库，也可重复执行；它不移除任何
sealed 约束。测试中移除约束的行为受原来空库、限定角色、loopback、PG 版本及完整
持久化设置检查约束。生产接线仍需要真实 provider 的全成本上界、受控出口与旧
writer 退役、普通服务接线以及整合负载验证。
