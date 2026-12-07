# 隔离分片的轮转与原请求恢复

本阶段增加模型层私有轮转协调器和最多 8 个预拨分片的选择器。代码仍由隔离测试能力、独立 PostgreSQL 会话设置和 SQL 中的 `CHECK(false)` 共同封闭；普通钱包入口、生产 factory 和凭据 writer 接线保持现有状态。

## 持久轮转步骤

`beginRotation` 在一个外层事务中停止原 grant，并保存不可变 intent。intent 固定原 User、原有限 Key 身份及修订、原 funding epoch、holder generation、原拨款 ID、归还 ID、下一拨款 ID、下一拨款金额和租期秒数。相同 intent 可以回放；同一原代次不能换一套操作 ID 再归还或拨款。

`resumeRotation` 只读取该 intent，依次完成：

1. 重读原身份并确认原 grant 已停止。
2. 按原 request ID 读取最多 4,096 条历史。每个仍为 `lane_held_v1` 的原请求使用现有从未派发取消操作；每个 `lane_observed_v1` 使用其持久原生用量结算。两个操作各自提交，随后才考虑关闭 grant。
3. `lane_dispatched_v1`、`lane_unknown_v1`、`lane_review_v1` 保留原资金占用，返回可识别的 pending 状态。租约或等待时间经过都不会合成用量或释放这些资金。
4. 对有历史的 grant 调用完整 used-inventory 关闭操作；对完全没有 owner 的 grant 调用 unused-return 操作。归还必须由原逐笔证据和原有限 Key 校验支持。
5. 再次核验已提交的关闭回执，使用原资金 primitive 创建下一 epoch/generation，并在同一个拨款事务中保存不可变完成记录。

下一 grant 的绝对租约使用拨款事务内的数据库时钟计算。完成记录和原拨款 transfer 都保存该绝对时间；回放使用已提交原值。已经到期或已被更后代次取代的完成记录仍可作为历史回执读取，不能因此重新延长租期或派发请求。

任何阶段发生 SQL 错误、取消或 COMMIT 确认丢失，都返回空的最终 receipt。已经提交的较早阶段保留在数据库中，重试相同 intent 即可识别。不存在因回包丢失而替换操作 ID、换 Key、转入普通钱包或重复创建资金的路径。

## 锁与权限

轮转先取得 group namespace 锁，再操作原控制代次及 grant。关闭和拨款继续使用既有的 namespace → 原 User → 原 Key → control → grant 顺序。逐 owner 恢复单独提交，不会在持有一个 grant 锁时继续等待第二个 owner。

所有历史选择与原 intent 读取使用本事务的 `row_security=off`；被 RLS 隐藏的行导致错误，不能被解释成空历史。原资金、Key 指纹、授权修订、逐笔用量与关闭校验均继续执行。旧债务可以按已提交证据结清；当前身份被撤销或修订变化时，下一次新拨款仍拒绝。intent 不刷新权限或替换原资金来源。

不可变 intent 固定了原授权修订。原身份发生变化后，该 intent 可以完成旧代次的结算和返还，但不能自动改用新修订续拨。恢复新请求需要新的合格分片配置和当前授权验证。

## 有界分片选择

`paidLaneV1LoopbackAllocator` 接收最多 8 个已提交预拨的 grant。所有候选必须绑定同一原 User、原有限 Key 指纹及相同授权修订，不能混入其它账户或资金来源。

选择器先按全局原 request ID 查找历史。已存在的 owner 只能按原 grant 回放；候选顺序变化不能把未知提交的请求转到另一个 grant。没有原 owner 时，选择器读取当前 grant 状态、数据库时间、可用额度和包含终态历史的 4,096 条上限，只筛掉无可用容量的候选。

每次调用最多执行一次真正的 `Reserve`。该操作仍重新验证全部授权和金额，并通过已有数据库串行锁和全局 request ID 唯一性裁决。选中后遇到最后一个历史槽竞争、SQL 错误或 COMMIT 确认丢失，原错误直接返回，不继续尝试其它分片。选择阶段的读取不构成派发许可。

4096 是每个 grant 的历史总量上限，结算或取消不会释放历史槽。停止并逐笔关闭旧代次后，下一代次拥有独立容量；旧 owner、原用量、事件、拨款和归还记录全部保留。新的 allocator 需要显式接收已确认完成的下一代 grant 引用。

## 实际验证入口

新增源码用例：

- `TestBillingLaneV1RotationIntentIsClosedAndBounded`：固定原身份、金额和租期边界，以及缺少隔离能力时的拒绝。
- `TestBillingLaneV1RotationRecoveryPostgres`：已存在账务的幂等 schema 升级；三处实际 outer COMMIT 后丢确认；下一拨款延迟约束失败全回滚；未知 owner 阻止关闭；原 Key 撤销、RLS、双 backend 竞争；到期后保留原租约；后续代次完成后回读旧 rotation；已观察 SSE 的真实进程 SIGKILL 后由 replacement 按原 ID 结算、关闭和续拨。
- `TestBillingLaneV1AllocatorRetainsOriginalScopeAndBound`、`TestBillingLaneV1AllocatorPostgres`：固定范围、已预拨 peer 的实际原生 SSE、未知 Reserve 提交后保持原路由、真实 SQL 失败时不在 peer 重试。失败 INSERT 次数由 PostgreSQL 非事务 sequence 独立记录。
- `TestBillingLaneV1OwnerCapacityPostgres`：复用真实提交的 4,096 条旧历史，证明下一代能创建首个 owner，而旧代次历史和原资金证据保持不变。

各 PostgreSQL 顶层 fixture 要求独立空数据库，使用真实 PG 18.6/18.7 的 `fsync`、`full_page_writes`、`synchronous_commit`。源码用例与实际执行结果分开记录，执行报告必须包含精确 source SHA、原始日志、零 SKIP 和正常停库证据。

## 与实际运行接线的关系

已封闭的 SSE seam 将原生 response body 在 headers 和数据库 fence COMMIT 确认后一次性交出；轮转可以随后停止原代次，已开始的原 body 继续取得原终态证据。原流尚未完成时，未决 owner 会阻止该 grant 关闭。既有 120 秒流和真实进程恢复用例需要在最终整合 SHA 复跑。

本协调器没有注册进普通 Worker 或生产转发 factory。开启生产分片仍需要当前协议和提供商的真实预算/终态证明、所有授权 writer 的切换合同、节点失联时的进程或出网隔离，以及部署侧原 writer 停止与排空见证。隔离轮转不以“租约到期”代替这些派发隔离条件。
