# Canvas 返回控制台兼容回归

2026-12-08 12:03:57–12:04:12（UTC+8；原始日志为 04:03:57–04:04:12 UTC），Go 1.27.4，`GOMAXPROCS=2`、`GOGC=30`、`GOMEMLIMIT=768MiB`、`go test -p 1`。

| 测试 | 实际通过 t.Run 用例 |
| --- | ---: |
| `TestCanvasConsoleCompatibilityRedirect` | 13 |
| `TestWebFallbackResponseSecurityContract` | 46 |
| 合计 | 59 |

2 个顶层测试通过，61 条 Go pass 结果（含顶层），0 失败，进程 exit 0，总耗时 14.47 秒。具体命令、时间与源码标识在 `run.json`，逐项输出在 `tests.jsonl`。

新增回归通过真实 `httptest.NewServer` HTTP 客户端验证 GET/HEAD 的 `/console` 和 `/console/` 返回 302，目的固定为 `/dashboard/overview`，保留重复查询参数且 CRLF 值始终编码在查询中；响应为 no-store。另核对嵌套路径、相近路径、POST 和已被插件处理的入口保持既有行为，并验证禁用前端的构建继续返回 JSON 404。既有 SPA/静态安全 fallback 回归一并通过。

原 Canvas 返回控制台按钮的浏览器导航结果由浏览器验收记录给出；此目录记录 HTTP 路由契约回归。
