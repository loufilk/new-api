# 速度计费面板浏览器验收

## 验收对象

使用真实生产 `web/dist`，在本工作区启动独立 Chromium Headless Shell 156.0.8078.79。所有账户、余额、队列和重放响应由 `qa-server.py` 合成；测试不连接生产。浏览器时区为 `Asia/Shanghai`，界面语言为简体中文。

后端实际鉴权及 PostgreSQL/Redis 行为由独立后端测试验收，结果见 `../backend/`；本报告验证生产前端的真实渲染和交互。截图中的 ClickHouse 状态来自合成 API 配置，本轮没有运行真实 ClickHouse 实例写入测试。

## 结果

`browser-report.json` 记录 15 项通过的行为检查：中文页面与配置展示、桌面/手机页面宽度、手动刷新、5 秒自动刷新、浏览器刷新恢复、手机表格局部横向滚动、死信退款事件重放确认弹窗尺寸、取消不发送重放请求、确认仅发送一次请求并刷新死信、Redis 采样未知状态、状态接口错误与重试入口、空队列、320px 窄屏、普通用户跳转 403，以及无未处理 JavaScript 异常。部分检查组合在同一项中。

最终产品变更只把本页面指标区域的四列断点从 `xl` 移到 `2xl`。随后完成生产重建及 10 项面板回归。`layout-report.json` 再次检查最终构建：1440px 为两列、1920px 为四列、390/320px 为单列；页面宽度不超出视口，所有指标说明的 `scrollWidth` 不大于 `clientWidth`。

## 推荐截图

- `desktop-overview-zh.png`：最终 1440px 两列概览。
- `wide-desktop-overview-zh.png`：最终 1920px 四列概览。
- `desktop-configuration-deadletters-zh.png`：当前配置、ClickHouse 标记、连接池和失败事件。
- `mobile-overview-zh.png`：最终 390px 手机概览。
- `small-mobile-overview-zh.png`：最终 320px 窄屏概览。
- `mobile-replay-confirmation-zh.png`：手机死信退款事件重放确认弹窗。
- `mobile-deadletters-scrolled-zh.png`：表格局部横向滚动。
- `mobile-redis-unavailable-zh.png`、`mobile-status-error-zh.png`、`mobile-empty-deadletters-zh.png`：故障和空状态。

## 环境与复现

Browser 插件缺少 originating browser context，云浏览器无法连接工作区 localhost。工作区预装 Chromium 启动器缺少二进制；Playwright 官方下载端点返回 HTTP 403。最终使用 Debian 官方分发源的 `chromium-headless-shell` 与同版 `chromium-common`，局部解包到 `runtime/browser-deps`，系统和项目依赖均未修改。来源和哈希见 `debian-browser-package.json` 与 `debian-browser-common-package.json`。

`qa-browser.cjs` 是完整交互验收脚本；`qa-layout.cjs` 是最终断点验收脚本。脚本在独立浏览器上下文中运行，自行启动同进程环境的本地 QA server，结束后关闭浏览器和 server。GitHub release 查询在测试中返回合成空列表，其他外部请求被阻止。

最终生产源码为 `0ca4c2353ac584d2233aa3a6580dbf9881f4564d`。完整 15 项交互报告来自 CSS 断点调整前的相同功能代码；最终断点调整后的构建由 `layout-report.json` 核对。

生产包路径、源码 SHA 和 `index.html` 哈希见 `../frontend/production-dist.json`。类型检查、构建和 Vitest 日志见 `../frontend/`。

## 原始脚本的路径

原始执行脚本保留实际工作区绝对路径 `/workspace/scratch/c59f0c8a99ab`，方便核对执行记录。异地复现时，将 `qa-server.py`、`qa-browser.cjs`、`qa-layout.cjs` 中该前缀替换成新的工作区根目录；保持 `new-api/web/dist`、`runtime/browser-deps/usr/lib/chromium/chromium-headless-shell` 和 `review-evidence/ui` 的相对布局，或同步调整对应常量。先按前端命令构建同一源码，再运行脚本；合成 API fixture 和截图不可用于证明线上 ClickHouse 已启用。

最终源码的类型检查通过，退出码 0、耗时 56.70 秒，120 秒上限未触发；完整结果见 `../frontend/typecheck-final-bounded-result.json`。所有浏览器与 QA server 已在原脚本 `finally` 中关闭，收尾类型检查没有启动浏览器或 QA server，且已清理其自有进程组。
