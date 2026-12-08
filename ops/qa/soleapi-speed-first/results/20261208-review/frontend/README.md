# 最终前端构建与回归证据

最终产品源码：`3d7c62681986a48bf3823f5859778514686090c0`。此前面板布局验收源码为 `0ca4c2353ac584d2233aa3a6580dbf9881f4564d`，tree `99807b6549ba37f5cc5170bc235fe76fff7d5d70`。

## 已完成验证

| 检查 | 结果 | 原始结果文件 |
| --- | --- | --- |
| 首轮生产构建 | PASS，10.63 秒 | `build-result.json` |
| 首轮完整类型检查 | PASS，13.22 秒 | `typecheck-result.json` |
| 四个受影响测试文件 | 28/28 PASS，11.87 秒 | `regression-result.json`、`regression.log` |
| 最终断点调整后生产构建 | PASS，74.57 秒 | `layout-build-result.json` |
| 最终断点调整后面板回归 | 10/10 PASS，71.71 秒 | `layout-panel-test-result.json`、`layout-panel-test.log` |
| 0ca4c235 布局调整后干净源码类型检查 | PASS，56.70 秒；exit 0；120 秒上限未触发 | `typecheck-final-bounded-result.json` |
| Chromium 交互与布局 | 15 项行为通过，最终四种视口布局通过 | `../ui/browser-report.json`、`../ui/layout-report.json` |

首轮结果中的本地 commit `1b50b6102fd06222e1c50ef14c00d223e4ab116f` 与远端 `7cc907bf4f2be4cbc0b2436584e5fed26ea4bc38` 的 tree 相同。随后 `af4b38b3` 只更改后端测试 fixture 和设计说明；最后 `0ca4c235` 只把指标卡四列断点由 `xl` 移到 `2xl`。源码 tree 对照记录在 `source-tree-equivalence.json`。最终构建日志记录的是提交前已应用的相同单行补丁，产物核对记录在 `production-dist.json`。

## 类型检查资源与首次失败记录

最终断点补丁之后的两次普通 typecheck 进程曾收到 SIGKILL，日志未出现 TypeScript 诊断；原始结果保留在 `layout-typecheck-result.json` 与 `layout-typecheck-retry-result.json`。随后采用 `GOMAXPROCS=2 GOGC=30 GOMEMLIMIT=768MiB bun run typecheck`，120 秒上限，完成最终完整类型检查。旧会话只留下启动输出的 `typecheck-final-bounded-incomplete.log` 也保留，不把该不完整运行计为成功。

收尾检查在独立进程组中执行，结束后清理自有进程组。本轮收尾未修改产品源码、依赖或 lockfile，未重跑已通过的无关测试。

## 浏览器数据范围

使用最终生产包与真实 Chromium，API/session 数据为隔离合成 fixture；它验证页面渲染、刷新、权限跳转、确认与单次重放交互。真实服务端鉴权和 PG/Redis 行为见独立后端/集成结果。截图内 ClickHouse 状态为合成配置展示，本轮没有真实 ClickHouse 实例写入验收。

## 最后文案修复后的验证

提交 `3d7c62681986a48bf3823f5859778514686090c0` 的前端变更为额度设置页的 3 处说明、对应 7 语种和现有测试查询标签。说明准确区分严格模式的信任旁路、表达式定价与旧倍率定价的预留计算，字段 key/API 和计价业务逻辑不变。

- 原有设置页回归 `pre-consume-settings.test.tsx`：11/11 PASS，5.28 秒；覆盖正小数保存、非法值拦截、零信任阈值保存等。
- 最终生产构建：PASS，11.14 秒。
- 首次最终文案类型检查：58.26 秒时 SIGKILL，exit -9；没有 TypeScript 诊断，未触发 120 秒超时。该失败原始结果保留，不能归因为 OOM；当前沙箱未暴露 cgroup memory 事件。
- 同版本单线程/单 builder 完整类型检查：**PASS**，76.45 秒，exit 0，无类型诊断，120 秒上限未触发。实际命令为 `GOMAXPROCS=1 GOGC=30 GOMEMLIMIT=512MiB bun run typecheck --singleThreaded --builders 1`，日志确认参数完整到达 `tsc -b`。先确认同一 TypeScript 7.0.2 支持的内部并发控制，再执行这一不同配置；没有修改检查范围或类型规则。

上述原始日志与结果为 `finalcopy-*-result.json`、`finalcopy-*.log`。三个命令串行执行，结束后清理各自进程组；没有遗留浏览器或 QA server。最终生产包 provenance 已更新在 `production-dist.json`，前版记录保存在 `production-dist-before-finalcopy.json`。原有浏览器与布局证据仍对应此前记录的源码，本次文案补丁没有重新运行全套浏览器或后端 A/B。

单线程检查结果与日志为 `finalcopy-typecheck-singlebuilder-result.json`、`finalcopy-typecheck-singlebuilder.log`；参数预检为 `finalcopy-typecheck-singlebuilder-help.log`。结束后已清理自有进程组。只读诊断说明、原生编译器 help/buildinfo 和源码文案差异记录一并保留。
