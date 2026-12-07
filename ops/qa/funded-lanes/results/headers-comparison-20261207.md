# 分片后 P95 的连接池瓶颈：修复前后实测

## 结论

同一热账号的请求已经避开根钱包和 Key 写锁，但 dispatch 事务仍等待上游响应
headers，导致有限的 PostgreSQL 请求连接池排队。把 dispatch fence 释放点移到
**实际完整 socket 写入并收到 COMMIT 确认之后**，该轮固定负载的请求池等待降至 0，
热账号普通响应的网关首内容额外耗时 P95 从 31,972.61 ms 降到 53.92 ms。

这是六秒固定到达率诊断的实测结果。30 分钟稳定性、120 秒 SSE、阶梯负载及
完整 PostgreSQL → ClickHouse 故障恢复使用后续正式 profile 独立验收。

## 两轮固定条件

| 项目 | 配置 |
|---|---|
| 热账号 | 3,000 RPM，固定到达，共 300 次 |
| 普通对照账号 | 60 RPM，共 6 次 |
| 到达窗口 | 6 秒 |
| 热账号构成 | 270 次 buffered、30 次 SSE |
| 上游 headers 延迟 | 每次 2 秒 |
| SSE 持续时间 | 首内容后 2 秒 |
| 资金分配 | 8 个 grant |
| SQL pool | funded request 16、funded control 4、ordinary 16 |
| 单笔实际用量 | 输入 128、输出 16、14 quota |
| lane 最大预留 | 15 quota |
| 客户端重试 | 0 |

`first_overhead_ms` 是每个原始请求的客户端首内容时间减去同一 upstream attempt
的 native 首内容时间，再对这些差值计算分位数。它没有用两个独立 P95 相减。

## 实测结果

| 指标 | 修复前 | 修复后 |
|---|---:|---:|
| 首次 HTTP 成功 | 306 / 306 | 306 / 306 |
| 热账号 buffered 首内容 P95 | 33,993.71 ms | 2,075.13 ms |
| 热账号 buffered 网关额外耗时 P95 | 31,972.61 ms | 53.92 ms |
| 热账号 SSE 首内容 P95 | 35,726.79 ms | 2,067.83 ms |
| 热账号 SSE 网关额外耗时 P95 | 33,705.14 ms | 46.41 ms |
| 普通账号首内容 P95 | 2,155.52 ms | 2,139.96 ms |
| 普通账号网关额外耗时 P95 | 134.71 ms | 118.18 ms |
| funded request pool 峰值 | 16 / 16 | 2 / 16 |
| funded request pool 等待次数 | 1,447 | 0 |
| funded request pool 累计等待 | 5,667,132.17 ms | 0 ms |
| lane 根钱包 / Key 写锁 | 0 / 0 | 0 / 0 |
| PostgreSQL deadlock | 0 | 0 |
| 采样同时锁等待者峰值 | 0 | 0 |
| 排空后的 lane settled | 206 / 300 | 300 / 300 |
| 排空后的未决 lane owner | 94 | 0 |
| 剩余 held quota | 1,410 | 0 |
| 完成归还的 grant | 0 / 8 | 8 / 8 |

修复前经历完整的 180 秒 financial drain 后仍有 94 个 `lane_dispatched_v1`
owner；因此该轮资金检查失败。它们的 hold 保留，没有修改 owner、伪造使用证据、
超时退款或人工强制结算。

修复后 300 个 lane owner 与 6 个 ordinary owner 逐笔对账通过，总花费 4,284
quota，8 个 grant 全部关闭并归还，统计和日志修正队列排空。实际 write fence
P95 为 **17.961 ms**，后续 headers 等待 P95 为 **2,022.185 ms**，两段分别记录。

## 为什么增加分片仍会有高 P95

分片缩短了共享资金行的串行等待，但每个发送请求仍可长期占有一个 SQL 连接。
该 profile 每秒到达 50 个热请求，上游平均等待约 2 秒，headers 阶段同时在途的
请求约为 100 个；16 个请求池连接无法承载每个在途请求各占一个连接的设计。
因此 PostgreSQL 没有行锁等待，也会出现大量 `sql.DB` 取连接等待。

修复保持原授权和单次 dispatch 协议，改变连接持有边界：

1. 在事务内校验原 owner、lane generation、Key 与 provider 绑定。
2. 由专用 HTTP/1 transport 验证实际写出的完整 Content-Length 和 body digest。
3. 完整 socket 写入后确认 COMMIT，释放事务和请求池连接。
4. 使用原请求上下文等待 headers、完整 buffered/SSE 使用证据，再按原 owner 结算。

Go 1.27.4 的真实运行实验证明 `httptrace.WroteRequest` 可以早于最后一次
`bufio.Flush`，不能作为完整 socket 写入证据。实现使用实际连接 Write 的确认。
部分写入、丢失 COMMIT 确认和缺失终态 usage 都保留原 dispatched owner，禁止重发
或按 TTL 释放 hold。TLS 仍验证证书和主机名，复用连接上的旧 receipt 无权关闭新请求。

## 版本与证据

| 对象 | 身份 |
|---|---|
| 修复前参考源码 | `c78677ed934f1fb47edf3017e340a77a75bd333c` |
| 修复前参考 tree | `8752e25f0dadbe21d88599c6874ed6d9fde98016` |
| 修复前实际 WIP 二进制 SHA-256 | `8ccf113b787a95553cf41d043579a9137dae37463493dc19fa21949cef9c779b` |
| 修复后源码 | `40a66308613f83a5d396769a42fd6f667eb9a913` |
| 修复后 clean build | `vcs.modified=false`，Go 1.27.4 |
| 修复后二进制 SHA-256 | `88eed96f230df0987d963ba8ecbfa0c95e513b4903cce8ae4ef8c2cf2502a364` |

修复前保留 WIP 可执行文件实际 hash 和关键源文件快照，不能将参考 tree 冒充为
该可执行文件的 clean-build 身份。修复后使用已保存的干净提交构建。

机器可读汇总在同目录：

- `headers-before-20261207.json`
- `headers-after-20261207.json`

原始证据目录分别为 `funded-headers-before`、`funded-headers-after`，包括原始
逐 ID HTTP/SSE 记录、完整压缩进程日志、PG 一致快照、pool 观察、配置和二进制
来源。上述诊断没有产生正式 sustained/ClickHouse acceptance pass。

## 配套回归

真实 PostgreSQL 并发和 COMMIT 边界测试通过（5.897 秒）。真实服务入口的
16 个场景通过（8.432 秒），其中 6 个请求同时等待 headers 时，独立请求池的
2 个连接仍都能被其他事务取得。ordinary wallet 模型与服务回归分别通过
（4.668 秒、21.626 秒）。最终复用连接修复的 race 测试通过（1.118 秒）。
