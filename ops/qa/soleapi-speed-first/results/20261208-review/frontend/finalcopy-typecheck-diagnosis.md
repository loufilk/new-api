# 最后一次类型检查进程诊断

## 可确认事实

- 源码为 `3d7c62681986a48bf3823f5859778514686090c0`，实际命令为 `GOMAXPROCS=2 GOGC=30 GOMEMLIMIT=768MiB bun run typecheck`。
- 外层执行器记录退出码 `-9`，日志明确输出两个脚本被 `SIGKILL` 终止；运行 58.26 秒，120 秒 deadline 未触发，没有 TypeScript 类型诊断。自有进程组随后清理。
- 当前诊断进程的 `/proc/self/cgroup` 为 `0::/`，`/sys/fs/cgroup/memory.max`、`memory.current`、`memory.events` 等均不存在。`finalcopy-typecheck-resource-snapshot.json` 保存具体读取结果。诊断时 `/proc/meminfo` 仅描述当时可见系统内存，不能解释此前的终止；没有可归因的 OOM 事件或事发峰值数据。
- 已安装编译器包为 TypeScript **7.0.2**。`node_modules/.bin/tsc` 指向 `typescript/bin/tsc`，其导入 `lib/tsc.js`；后者解析 `@typescript/typescript-linux-x64/lib/tsc`，优先 `process.execve(exe, argv)`，不可用时调用 `execFileSync(exe, argv, {stdio: "inherit"})`。
- 启动器没有覆盖环境变量；本地 Node 类型文档写明 `process.execve` 的 env 默认 `process.env`。执行器明确设置 Go 环境变量，因此源码路径支持环境继承；没有保存失败时原生进程 `/proc/<pid>/environ` 的独立快照。
- 原生二进制构建信息为 Go 1.26.4、`github.com/microsoft/typescript-go/cmd/tsgo`；二进制 SHA256 为 `4f2de678286401759b3fb4475bafe35b8f32b4b3a07d92642bbf37eadc9b34a4`。
- 与此前 typecheck 通过的 `0ca4c235` 相比，9 个前端文件只更改 3 条说明/标签、7 语言的对应键值、现有测试标签和 JSX 换行；没有新增类型声明、结构、导入、控制流、API字段、依赖或类型配置。逐文件结果在 `finalcopy-typescript-diff-review.json`。

## 同版本的明确并发控制

只运行了原生 `tsc --help --all`，没有重新进行类型检查。帮助确认：

- `--singleThreaded`：Run in single threaded mode。
- `--builders`：Set the number of projects to build concurrently。

源码项目有 app/node 两个 references。这两个选项可以关闭编译器内部多线程并将项目构建并发设为 1，保持相同版本、相同项目和完整检查范围。它们降低并发度；当前没有实测内存比较，不能承诺一定消除 SIGKILL。

如果主任务决定进行一次补充检查，建议在完整 Go smoke 结束后直接调用同一原生编译器，仍设置 deadline 和自有进程组清理：

```sh
GOMAXPROCS=1 GOGC=30 GOMEMLIMIT=768MiB ./node_modules/@typescript/typescript-linux-x64/lib/tsc -b --singleThreaded --builders 1 --extendedDiagnostics
```

上述命令**尚未运行**。直接调用避免 Bun/Node 包装层，扩展诊断用于在完成时记录编译器计数和内存报告；不改变类型检查规则。

## 最终单线程检查结果

在主任务确认完整 Go 构建与 HTTP smoke 已结束后，采用同一编译器的一次低并发完整检查：

```sh
GOMAXPROCS=1 GOGC=30 GOMEMLIMIT=512MiB bun run typecheck --singleThreaded --builders 1
```

先通过显式 `bun run check -b --singleThreaded --builders 1 --help` 验证 build-mode 参数，退出 0。`bun check` 会拦截自己的 `--help`，故参数预检显式选择 `check` 脚本；实际完整检查仍走项目原 `typecheck` 脚本，日志确认转发至 `tsc -b --singleThreaded --builders "1"`。

最终 **PASS**：76.45 秒，exit 0，无类型诊断，120 秒上限未触发，自有进程组已清理。源码为 `3d7c62681986a48bf3823f5859778514686090c0`。结果在 `finalcopy-typecheck-singlebuilder-result.json`；原 SIGKILL 记录保留，此次通过不提供此前终止原因的证明。
