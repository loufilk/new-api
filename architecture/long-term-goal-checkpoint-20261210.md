# NewAPI 长期 Goal 检查点（2026-12-10）

本附录记录开发分支 `goal/im26-long-horizon-20261210` 在 [`d03f8c3`](https://github.com/loufilk/new-api/commit/d03f8c307add20c55c92ee5055647131110ecdab) 的进度，不改写[当时的暂停交接](https://github.com/loufilk/new-api/blob/c681688f656b7947c25b93336c12f5f3ca687cab/architecture/long-term-goal-handoff.md)，也不授权发布或新一轮压测。后续验证限于同一隔离环境，不另开执行环境、不在 Windows 上运行，不改 `main` 或生产。

## 源码与定向回归

按仓库同一物理行口径，起始 [`49e3eb6c8`](https://github.com/loufilk/new-api/commit/49e3eb6c83dfd3b9e16997986c9cbbbe1a6a1ade) 为 **616,573** 行，当前 **616,808** 行，累计净增 **235** 行。近期管理设置复用减 **72** 行，三类 relay 共用单次调用与状态判定减 **6** 行；后者的测试源码行数不变。减半门槛仍为 **308,286** 行。

- **后端 `d03f8c3`：** 用 Go 1.27.5 通过 **30 项**定向用例：音频转写、Embedding、Rerank 转换和原样透传共 **20/20**，与父提交逐项对照；重定向与 token 传输 **8/8**，独立请求体读取 **2/2**。两个 `service` 直测因默认会启动 SQLite 而未运行，不计入 30 项。
- **真实 Chromium [`6e388b9`](https://github.com/loufilk/new-api/commit/6e388b99c9e2abea5689dec78bacc2a159378996)：** 桌面 Header **9/9**，覆盖登录、键盘与标签、主开关与子开关联动、保存、重载和重置。绘图与日志页只验证渲染和草稿操作，没有保存；本轮不含移动端或全站浏览器验收。
- **前端 [`66d4429`](https://github.com/loufilk/new-api/commit/66d442994d11a4828f9e8a8a220df41926990ae8)：** 仅修改测试夹具。Bun 1.4.5 下完整类型检查通过，指纹展示 **25/25**、原始语言包 **15/15**。

## 容量、账务与 ClickHouse

- **历史 30 分钟诊断：** [`d0885b3`](https://github.com/loufilk/new-api/commit/d0885b349df861cf7f5bbc7e8f98c07d274b89b0) 在 PostgreSQL 18.6 + Redis 8.8.0 的隔离 Chat 单场中，**91,800/91,800** 个请求首次及最终成功。原验收器按旧收据口径检查实际走 `speed_first` 的请求，退出码为 **3**。其后用保留的数据按请求 ID 复核，**91,800** 笔与新模式的收据、用量、钱包和 Key 扣减吻合；原失败记录保留。这不是修订验收器下的 30 分钟通过，也不代表其他协议、依赖组合或持续容量通过。
- **后续短验：** [`a865dd6`](https://github.com/loufilk/new-api/commit/a865dd69ae15e28ba7324017847f230730fb8c88) 在同一对照组合独立验证 `strict`、`speed_first`，各 **30 秒、90/90** 首次成功并通过各自对账。PostgreSQL 19.0 + Redis 8.12.2 仍是候选组合，不能套用上述旧组合的新验收结果。
- **ClickHouse：** 管理专页仍只展示配置，实时连接、延迟和账务对账未知；早期在真实隔离 ClickHouse 上读通展示日志，是独立证据。新观察器暂缓接入（HOLD）。26.11.12.3 的一次隔离启动记录首条错误 **107**（找不到 cgroup 当前内存文件），进程退出 **210**；未达到认证就绪或 SQL／权限校验，缺失路径及最终退出根因未证实。PostgreSQL 仍是账务权威，展示日志与计费投影分开判断。
- **资源与性能：** PostgreSQL 18.6 路由微基准在锁定依赖准备阶段受阻，官方模块代理无法解析，未运行基准或测得性能结果。当前检查点的定向回归收尾，可写持久盘为 **3,215,613,952 B**，低于长跑启动门槛 **3 GiB**。这是该次实测，不是未来容量估计；长跑须在同一候选完整构建及准备留证后复核磁盘、临时空间与内存。**10,000 RPM、延迟 SLO、整站 100 倍、源码减半和全功能等价均未验收达成。**

## 下一步

1. 先在资源合格时恢复锁定依赖，跑可复现的 PostgreSQL 路由微基准，实测阶段耗时和错误率；不从局部结果外推整站。持续验收用同一已回读提交、隔离数据和模拟上游，对照两套依赖，分别验证指定模式、流式收尾和逐笔账务。
2. ClickHouse 先定位并留存真正的终止错误，再用真实隔离服务验证只读权限、逐 ID 对账、断连和恢复；不把日志可读当作计费投影健康。
3. 每次只合并有行为对照和回退路径的重复逻辑。原始失败、逐笔证据及校验结果独立保留；只使用权属明确的临时材料，不公开凭据、账户资料或原始日志。

## 2026-12-10 UTC checkpoint: be244d1

- **Source:** [`be244d1`](https://github.com/loufilk/new-api/commit/be244d1ac652ee4045c26a707cef65d8cf4832cd) was saved and read back. Using the original product-source counting rules, it has **617,287 lines**, up **714** from the 616,573-line starting point. The cap is **308,286 lines**, requiring a further net reduction of **309,001**. The latest settings cleanup removed **48** product lines across four files; review was static only.
- **Runtime and performance:** The isolated accounting regression did not run because the build hit the temporary-storage guard. No new benchmark ran. The earlier 91,800-request Chat diagnostic kept its original verifier exit 3 despite a clean later reconciliation; the corrected verifier passed only two short runs of 90 requests each. [Historical routing measurements](../ops/qa/channel-routing/results.json) show a **362.18×** hot-route microbenchmark gain, but first-content p95 stayed around **33 ms** in the one-minute gateway comparison with two-second streams. Measure the synchronous routing-health PostgreSQL wait before changing that path. Sitewide **100×** and sustained **10,000 RPM** remain unverified.
- **ClickHouse:** The read-only display-log status candidate was not published. Inputs are prepared for **72** existing locale gaps; **150** unrelated historical gaps still need separate handling before the standard sync. No locale output or live ClickHouse validation was completed in this checkpoint.

This checkpoint changes documentation only. Nothing was deployed to production.
