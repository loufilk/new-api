# e3dfe9dd 检查点前端核验说明

后续收尾已修复本文记录的 About 测试类型错误和仪表盘订阅 lint 错误，完整 app/node TypeScript 强制重检、受影响测试及重新生产构建均通过。最新结果见 [收尾交付记录](../completion/README.md)；本文保留前一检查点的原始过程与资源中断记录。

版本：`v1.0.0-rc.51.chuanapi.im.23`

构建基础：`44b4bb5a4f68db725417e0b3b60005f2e30d7ea3` 加本轮 About 路由和仪表盘文案修复。

**最终生产构建通过，Canvas 21 项与 About/导航 14 项定向测试分别通过。当前整树 TypeScript 检查仍未完成：最后一次检查在 94.14 秒被 SIGKILL，峰值 RSS 约 1.88GiB，终止前没有 TypeScript 诊断。** 仪表盘设置文件另有一条本次改动前已存在的 lint 错误，已用 HEAD 原文件复现并单独记录。

机器可读汇总：[final-verification.json](final-verification.json)。`verification.json` 已更新为同一最终状态；此前 Canvas 检查点的完整 PASS 记录保存在 [canvas-checkpoint-verification.json](canvas-checkpoint-verification.json)。

## 1. 本轮产品修复

| 修复 | 具体变化 | 验证 |
| --- | --- | --- |
| `/about` 持续刷新 | 删除将当前 URL 再作为整页重载目标的路由钩子，恢复已有 About 组件；顶部入口使用站内导航 | 新增回归先失败后通过；最终 `4ff8b8cd…` 构建中，浏览器点击顶部链接能稳定打开 `/about` 并显示未设置内容说明 |
| 仪表盘设置直接显示 `&mdash;` | 单条源翻译键与七语言对应译文改成真实破折号“—” | JSON 语法、七语言键和值一致、TSX 格式通过；最终构建已在浏览器确认显示“仅 UI 粒度 — 数据仍按小时汇总” |

其余 19 个跳转入口进行了源码检查，未发现相同 URL 整页重载。该检查的范围与各路由定义见 [about-redirect-scan.json](about-redirect-scan.json)。

本轮没有实施 UX 结构重排。包含 159 个入口状态和关键操作观察的候选方案在 [UI 简化审查](../../../../upgrade/ui-simplification-review-20261208.md)。

## 2. 定向测试的范围与源码对应

| 测试批次 | 结果 | 对应源码与主要契约 |
| --- | --- | --- |
| Canvas | 3 文件、21 项通过 | 对应检查点 `44b4bb5a`；包含明确授权、取消、原始 state 与普通 search 语义、异常回跳拒绝、权限、配置保存、密钥轮换与草稿/缓存保护。最终构建中的对应 17 个改动文件与该检查点的 manifest 一致 |
| About/导航 | 2 文件、14 项通过 | 3 项 About 路由/内容用例，11 项顶部导航用例；测试夹具收窄为 `Pick<AnyRoute['options'], 'beforeLoad' \| 'component'>` 后再次通过。测试后这些 About 产品文件和测试文件未继续改动 |

Canvas 原始测试日志为 [final-tests.log](final-tests.log)，对应全量源码清单为 [frontend-source-sha256.json](frontend-source-sha256.json)。该清单保存的是构建时 `578657d1` 加工作区改动，随后验证与 `44b4bb5a` 检查点等价。

About 最后一次结果为 [about-final-tests-result.json](about-final-tests-result.json)，日志为 [about-final-tests.log](about-final-tests.log)，耗时 12.49 秒。两批测试的源码范围和最终哈希核对见 [final-test-scope-manifest.json](final-test-scope-manifest.json)。这两批既有结果分别保留，未把后续单条文案修改描述成重新跑过全部测试。

## 3. 最终生产构建与哈希

最终构建于 **2026-12-08 11:59:15（Asia/Shanghai）** 完成，耗时 **21.39 秒**，共 **2,028 个产物文件**。构建过程及后续核对均未发现前端源文件变化。

| 对象 | SHA256 |
| --- | --- |
| 前端源码清单聚合 | `f64bf651efa3ed31959c865fe0449fe2d9509b172ddb71bc5004c9553c253d7c` |
| `dist/index.html` | `4ff8b8cd26c386128038fd802e05ec608dbe268b3d438391520c8b9293a26a41` |
| 整个 dist 清单聚合 | `db8cd125aafaee77895a1c95ead19dc376e299a9a5c1d1dcc515fba4a0abc1c1` |

清单聚合对按文件名排序的“路径→文件 SHA256”JSON（紧凑分隔符）再做 SHA256。逐文件记录分别保存在 [最终源码清单](final-build-source-sha256.json) 与 [最终 dist 清单](final-dist-sha256.json)，构建参数、退出码和时间在 [final-production-build-result.json](final-production-build-result.json)。

HTML 直接引用的 JS/CSS 合计 3,189,317 原始字节、本地 gzip 850,352 字节；它不包含按路由、语言、字体等随后发出的请求，亦不是首屏耗时。见 [final-initial-assets.json](final-initial-assets.json)。

## 4. 当前整树类型检查

| 批次 | 参数与结果 |
| --- | --- |
| 44b 基线 | 单线程、1 builder、`GOGC=30`、`GOMEMLIMIT=512MiB`，通过；见 [attempt-3-typecheck.log](attempt-3-typecheck.log) 和检查点说明 |
| About 首次 | 同样的单线程/512MiB条件；391.74 秒后 SIGKILL，无 TS 诊断；见 [about-typecheck-result.json](about-typecheck-result.json) |
| 类型夹具收窄后 | 90 秒上限，超时后清理进程组，总计 95 秒，无 TS 诊断；见 [about-bounded-typecheck-result.json](about-bounded-typecheck-result.json) |
| 最终资源窗口 | 停止其他重型工作后，`GOMAXPROCS=1`、`GOGC=100`、`GOMEMLIMIT=1536MiB`，单线程/1 builder、180 秒上限；94.14 秒时 SIGKILL，未触发超时清理 |

最后一次采样进程组峰值 RSS 为 **1,962,656KiB**，子进程资源统计峰值为 **1,967,620KiB（约 1.88GiB）**。GC 日志最后记录的存活堆为 **1,767MB**，其中一轮回收持续 **46.56 秒**。这证实了资源与 GC 压力；执行环境未暴露 cgroup 内存上限与 OOM 事件文件，因此不能据此确定 SIGKILL 的发起者，也不能把没有 TS 诊断当成类型检查通过。

完整 GC 日志仅 **2,698 字节**，已全部保留，SHA256 为 `d6e6ba2ffa13ad4468a840b606e153623b3a04e334fd833b2d9f37630de2aa3f`。证据包括 [最终检查结果](final-typecheck-result.json)、[完整 GC 日志](final-typecheck-gc.log)、[RSS 采样](final-typecheck-rss.json) 和 [资源分析](typecheck-resource-review.json)。

## 5. Lint、格式与文案核对

Canvas 检查点涉及的 17 个 TS/TSX 文件通过 lint 与格式检查；About 本轮 4 个改动文件也通过。对应记录为 [final-lint-result.json](final-lint-result.json)、[final-format-result.json](final-format-result.json)、[about-lint-result.json](about-lint-result.json)、[about-format-result.json](about-format-result.json)。

仪表盘单条文案的七语言 JSON、翻译键和值核对以及 TSX 格式通过。该文件第 97 行 `form.watch` 的 `react(incompatible-library)` lint 错误在 HEAD 原文件与当前文件完全相同；本轮未扩展到表单订阅逻辑。见 [文案核验](dashboard-dash-verification.json)、[HEAD 基线 lint](dashboard-dash-baseline-lint.log) 和 [当前 lint](dashboard-dash-lint.log)。

## 6. 浏览器状态

浏览器验收由主流程执行，已记录 159 个入口的访问与可见状态。Canvas 配置名称修改、保存、刷新和恢复已通过真实 API 验证；member 直接访问管理页返回 403。主站重新嵌入最终 `index.html` SHA256 为 `4ff8b8cd26c386128038fd802e05ec608dbe268b3d438391520c8b9293a26a41` 的构建后，浏览器点击顶部 About 链接能稳定打开 `/about` 并显示未设置内容说明；`/system-settings/content/dashboard` 实际显示“仅 UI 粒度 — 数据仍按小时汇总”。两项最终构建复核均已通过，见 [最终浏览器记录](../browser/phase-3-canvas.json)。

OAuth 成功回调、OTP 有效挑战完整 UI、setup 最终提交及密码重置完整提交路径仍需各自的场景，不计为整条流程完成。[浏览器证据目录](../browser/)
