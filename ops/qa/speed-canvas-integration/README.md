# im.23 速度分支与 Canvas 接入验收

日期：2026-12-08（Asia/Shanghai）。开发分支：`feat/speed-canvas-integration-20261208`。本目录承接此前聊天中未完成的构建、真实服务联调、页面核对和交付记录。

## 最新收尾结果

在已推送检查点 `e3dfe9dd2741d189afb717f5e104a3336da2b2a0` 上继续完成：修复 About 测试读取不存在的路由字段、仪表盘 `form.watch` lint 错误，以及生产 Caddy 遗漏 `/console` 返回路径。完整 app/node TypeScript 强制检查已通过，原有检查规则与源码范围保持不变；最终生产前端和完整 NewAPI 构建成功，最终浏览器六项复核通过。

最新命令、源码对应关系、真实 Caddy 前后对照及浏览器复核见 [收尾交付记录](results/completion/README.md)。下方保留前一检查点的分层证据；其中类型检查中断和仪表盘 lint 遗留已由本次收尾解决。

## 被测版本与环境

- 应用版本：`v1.0.0-rc.51.chuanapi.im.23`。
- 本轮初始完整检查点：`44b4bb5a4f68db725417e0b3b60005f2e30d7ea3`；后续浏览器发现的问题及修复另见最终浏览器记录。
- 官方 NewAPI 对照：`6e40d9a639ff048ac4e0ac6634b724a8c16215cb`，26 个独有提交的取舍见 [上游评审](../../upgrade/upstream-speed-canvas-review-20261208.md)。
- Canvas 原版源码：`JerryMouseZ/canvas-studio@f45b663b691dec819b32b8b990b51386fac42f18`；1,049 个文件逐个核对 Git blob SHA 后构建。
- 实际隔离服务：PostgreSQL 18.6、Redis 8.8.0、完整 NewAPI 主站、Canvas Studio 前后端。模型供应商使用本地固定响应，以便逐笔复核账务。
- 测试账户与业务记录均由本地 fixture 生成；可用凭据、Cookie、授权码、共享密钥和数据库文件保存在私有运行目录。

## 已完成的分层证据

| 层次 | 检查内容 | 结果与记录 |
| --- | --- | --- |
| 后端定向测试 | Canvas 单次授权、身份绑定、密钥配置与轮换、架构/路由、精确邮箱与恢复流程 | 42 个顶层测试、75 个叶子用例，0 失败、0 跳过；[summary](results/backend/attempt-2/summary.json) |
| 上游选择性修复 | Claude schema/Chat/Responses 转换、Gemini 媒体用量与流失败边界 | 34 个顶层测试、111 个叶子用例，0 失败、0 跳过；relaykit 独立构建成功；[结果](results/upstream/RESULTS.md) |
| 128k 与速度账务 | 配置、四协议输出估价、Redis 准入、订阅、任务终态/退款、重试、批次/幂等、schema 只读检查 | 22 个顶层测试、40 个叶子用例，0 失败、0 跳过；[结果](results/speed/RESULTS.md) |
| 控制台兼容跳转 | Canvas 原始 `/console` 入口、GET/HEAD、查询参数、插件优先级和静态资源回退 | 2 个顶层测试、59 个实际子用例，0 失败；[结果](results/console-redirect/run.json) |
| 前端检查点 | 原始 state 保真、授权页和配置组件、全前端类型检查、受影响文件 lint/格式、生产构建 | 21/21 测试通过；[检查点核验](results/frontend/canvas-checkpoint-verification.json) |
| 浏览器问题修复后的前端 | About/顶部导航、仪表板文案、最终生产构建 | About/导航 14/14；最终构建通过，21.39 秒；[最终核验](results/frontend/final-verification.json)、[构建](results/frontend/final-production-build-result.json) |
| 数据迁移 | im.22 → im.23、新库、重复执行、钱包/Key/价格保留、最终 schema 对照 | 全部通过；[迁移与服务结果](results/local/RESULTS.md) |
| Canvas 源码与构建 | 1,049 个源文件 hash、frozen 依赖、Studio/Gateway/Server 构建 | 成功；[源码](results/canvas-source/source-verification.json)、[构建](results/canvas-source/build-summary.json) |
| 实际主站与分站协议 | 登录、授权、交换、会话、模型、普通与流式聊天/图片、逐请求扣费、安全拒绝与恢复 | 49 项检查通过；[报告](results/local/20261208T030904Z-qlp4ghy9/canvas-flow-1796699630660327425/report.md) |
| 原版 Canvas 浏览器操作 | 匿名、错误回调、真实授权、文本/图片生成、预览/历史、画布保存、资源页、返回主站 | 18 项 Canvas/返回流程观察及 2 项主站最终构建复核通过；[记录](results/browser/phase-3-canvas.json) |
| Canvas 浏览器账务回读 | 两笔页面生成对应主钱包、专用 Key、收据、日志、钱包流水及其他账户不变 | 85 项检查通过，0 差异；[结果](results/local/20261208T040541Z-qlp4ghy9/ui-billing-after-1796703409422530032/summary.json) |

顶层测试和叶子用例是两种统计口径，不能与含父测试的 PASS 标记数量相加。HTTP 联调检查也单独统计。

`e3dfe9dd` 收尾前的整树类型检查在 94.14 秒时收到 SIGKILL，峰值 RSS 约 1.88 GiB；[历史运行状态](results/frontend/final-typecheck-result.json) 保留原始失败证据。后续完整检查暴露并修复了 About 测试的 `TS2339`，当前 app/node 强制重检退出 0，耗时 79.75 秒，见 [本次完整通过结果](results/completion/typecheck-final.json)。

仪表板文件的 `react(incompatible-library)` 错误已通过现有 `useWatch` 订阅修复；控件启停和默认配置刷新两项交互检查、受影响文件 lint/格式均通过，见 [仪表盘本次核验](results/completion/dashboard-verification.json)。[前一检查点说明](results/frontend/final-verification.md) 保留当时的构建与测试记录。

128k 准入专项使用固定 131072 quota 的输出预算：4096 估价允许 32 个在途冻结，默认 131072 允许 1 个，显式 32768 允许 4 个，下一笔均拒绝且不会增加冻结或扣减 PG 钱包。Chat/Responses/Claude/Gemini 的实际请求输出上限保持原值；估价上限与最终实际用量结算分别验证。

## 四笔实际扣费核对

| 请求 | HTTP | 扣费 quota | 账务收据 | 消费日志 |
| --- | ---: | ---: | ---: | ---: |
| Chat JSON | 200 | 80 | 1 | 1 |
| Image JSON | 200 | 5,000 | 1 | 1 |
| Chat SSE | 200 | 80 | 1 | 1 |
| Image SSE | 200 | 5,000 | 1 | 1 |
| 合计 | | 10,160（$0.02032） | 4 | 4 |

每笔按主站 `x-oneapi-request-id` 对照实际 PostgreSQL 收据和管理 API 日志，并核对用户、专用 Key、渠道、模型、费用。钱包、paid 钱包、用户已用额度和同一 Canvas Key 已用额度的差额一致，普通用户控制台查询也同步一致。

重复关联复用原 Key；错 state、未允许/不匹配回调、授权码重放、浏览器账号错配均被拒绝。禁用 Key 后请求不能扣费，重新关联不会另发一个替代 Key；恢复 Key 后可继续关联。Canvas 数据库保存加密 Key，session 响应不暴露 Key。

首次图片请求暴露的是 fixture 价格表达式括号位置错误。已将测试数据改为 `tier("qa", fixed(0.01)) * image_count`，保留首次失败证据，并用真实配置 API 修正当前隔离数据后重新完成全部四笔联调。

## Canvas 浏览器两笔生成的账务核对

浏览器在原版 Canvas Studio 中完成主站授权，随后发送一笔文本和一笔图片请求。文本扣费 80、图片扣费 5,000，合计 **5,080 quota（$0.01016）**。实际图片是本地供应商提供的 1×1、70 B 固定响应；预览中的 HTML 图片已完成加载，创作历史保留同一对话的两条记录。

只读前后对账确认：会员 88102 请求数从 7 增至 9、已用额度增加 5,080、主钱包及 paid 钱包各减少 5,080；原 Canvas 专用 Key 1 的 used/remain 发生相同增减。新增恰好两张收据、两条消费日志、两条钱包流水和两个账务操作，没有新增用户、Key 或订阅，其他账户与 Key 余额不变。此批 85 项检查与前述 49 项协议联调分别保留。

## 浏览器核对方法

`ui-inventory.json` 从实际路由、分区与指南生成 159 个页面实例（65 个页面模板）。浏览器逐项核对为公开入口 74、会员 26、管理员 58、代理 1；包含合法配置下的页面、未配置说明及预期拒绝状态。实际记录见 [浏览器验收](results/browser/RESULTS.md) 和 [逐角色摘要](results/browser/authenticated-observed.tsv)。`/__qa/index` 只为真实页面提供入口，不模拟管理 API。

浏览器使用完整生产构建和真实主站。渲染核对、按钮/筛选/对话框交互、角色权限、外部依赖状态分别记录。测试角色由 QA 会话入口在服务端调用真实登录 API，并将原始会话 Cookie 交给浏览器，前端再通过真实 refresh 恢复；这证明真实会话下的页面行为，密码输入框提交的覆盖与 API 登录覆盖分别说明。

公开页面包含 48 篇指南；已操作模型搜索/表格/单位切换、榜单日期与模型详情、API 端点与 Python 示例、指南复制/锚点、接入向导与表单空值校验。`/about` 的整页刷新自循环已修复，14 项 About/导航回归通过，生产构建中的页面已实际稳定显示。

会员浏览器实际发送了文本 SSE 与图片生成请求，看到本地模型回复、生成历史和图片预览。管理员完成 Canvas 配置保存、刷新确认与恢复，会员直访设置页被拒绝。代理完成售价/成本/手续费预览，渠道创建跨页签必填校验有效。完整记录分别保留页面渲染、实际操作与外部依赖所需状态，未把打开页面等同于每个业务分支完成。

随后在原版 Canvas Studio 完成 18 项真实操作观察，包括创建画布、添加文本节点、保存后刷新恢复、配置/资产/素材/模板/技能页，以及点击原始 `/console` 链接返回主站。最终构建再次确认 About 稳定显示、仪表板显示真实破折号。托管预览只有一个公开 origin，两服务的浏览器检查采用固定应用选择器；配置和原始回调状态、Cookie、响应保持真实，具体方式见 [Canvas 浏览器预览设计](CANVAS-UI-PREVIEW.md)。

## 复现入口

- `run-local.py`：统一管理本地 PG、Redis、NewAPI、Canvas 和上游 fixture。初次运行构建与迁移；`--resume-latest --with-canvas` 恢复已准备的隔离状态。
- 冷缓存或前端更新后，可先运行 `run-local.py --resume-latest --refresh-build --prepare-only` 完成预编译，再启动受管预览；两个构建命令各保留 600 秒时限，服务就绪检查仍使用原时限。
- `canvas-flow.py`：真实 Canvas 协议与账务核对。运行中的 supervisor 读取私有 `control.json` 的固定 `canvas-flow` 动作，在同一进程网络环境运行该脚本。
- `results/backend/run-focused.sh`、`results/upstream/run-focused.py`：分别复现定向后端与协议测试，保留独立尝试编号。
- `run-speed-regressions.py`：使用独立 PostgreSQL/Redis 与新 attempt 编号执行 128k/速度账务回归，不共享 UI fixture。
- `ui-billing-readback.py`：通过统一 supervisor 的固定控制动作执行账务前后只读核对。
- `preview/package.json`：Sites 本地预览入口；使用 CLI 返回的 URL 打开浏览器。

生产部署步骤和两端配置见 [Canvas 接入说明](../../upgrade/canvas-studio-integration-20261208.md)；128k 估价及既有速度账务语义见 [速度分支评审](../../upgrade/soleapi-speed-review-20261208.md)。
