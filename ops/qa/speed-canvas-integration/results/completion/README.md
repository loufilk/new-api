# im.23 最终检查与部署接入收尾

本轮从远端已推送提交 `e3dfe9dd2741d189afb717f5e104a3336da2b2a0` 继续，仍交付到 `feat/speed-canvas-integration-20261208`，版本保持 `v1.0.0-rc.51.chuanapi.im.23`。此前 159 个主站入口、Canvas 实际授权/生成/历史、49 项协议检查和 85 项账务回读保留原有记录，本轮处理最后的检查缺口和实际部署路由问题。

## 已修复的问题

| 问题 | 修改 | 直接证据 |
| --- | --- | --- |
| 完整类型检查中断后遗留的真实类型错误 | About 测试原来读取当前 TanStack `RouterState` 已不存在的 `redirect` 字段；改为断言实际匹配状态为 `success`，继续验证真实页面内容 | [类型检查说明](typecheck-RESULTS.md)、[首轮 TS2339](typecheck-attempt-1.log)、[完整通过结果](typecheck-final.json) |
| 仪表盘已修改文件仍有 Compiler lint error | 复用 React Hook Form `useWatch` 订阅启停字段，保持控件、保存接口和默认配置刷新行为 | [仪表盘结果](dashboard-verification.json) |
| Canvas 返回控制台被生产反向代理送往静态首页 | 在原 `@new_api_ui` 中加入精确 `/console` 和 `/console/`，交给已有 Go 跳转；保留相似路径与子路径的原归属 | [真实 Caddy 前后验证](caddy-verification.json) |
| 分站接入说明缺少实际发布步骤 | 补齐固定源码、构建、迁移、启动、健康检查、主站分流、私有存储及正式域名验收命令 | [完整部署说明](../../../../upgrade/canvas-studio-integration-20261208.md) |

## 最终检查

| 项目 | 结果 |
| --- | --- |
| TypeScript 全部应用与构建配置 | `bun check -b --force --singleThreaded --builders 1 --extendedDiagnostics` 退出 0；两项目均完整重检，79.75 秒，无诊断 |
| 检查范围与源码 | 未新增排除或关闭规则；2,139 个源码/配置文件检查前后无变化，包含本次新增仪表盘测试 |
| About 与顶部导航 | 14/14；将旧的自身整页重载行为注入测试后，3 个 About 用例全部如期失败，恢复后源码 hash 一致 |
| 仪表盘真实组件交互 | 2/2，覆盖开关依赖控件和默认值刷新；修复前后行为一致 |
| 本次 TypeScript/TSX 文件 lint、格式 | 全部通过，零 lint 诊断 |
| 前端生产构建 | 退出 0，21.78 秒，构建期间源码未变；[构建参数与 hash](production-build.json) |
| 完整后端构建 | NewAPI 与受保护的 fixture seeder 均构建成功，NewAPI 嵌入本次最终前端；[构建与隔离依赖](../local/20261208T045649Z-qlp4ghy9/summary.json) |
| 最终构建浏览器复核 | 6/6：真实管理员会话、About 导航、仪表盘开关联动、页面布局、控制台返回及 Canvas 管理页 |
| 完整生产 Caddy 配置 | 官方 Caddy v2.11.9 `adapt` 与 `validate` 通过；下载包 SHA-256 与官方发布一致 |
| Caddy 真实 HTTP 回归 | 改前 6 个精确 console 请求误入静态站；改后 13/13 请求符合预期 |
| 既有反向代理路径检查 | 12/12 |

TypeScript 峰值 RSS 为 2,222,196 KiB，由子进程退出后的 `resource.getrusage` 记录。第一次完整运行成功暴露 `TS2339`，随后修正字段断言并再次强制检查。旧检查点的 SIGKILL 日志仍保留，不再作为当前检查结果。

前端最终 `dist/index.html` SHA-256：`d27766c099764bde11d98d8d03c8ea9375eb666836cde18b6bf078b2478734cd`。本次 About 与仪表盘源码和完整应用类型检查对应；历史 Canvas 21 项回归的相关产品源码未改，详见先前的 [前端检查点](../frontend/canvas-checkpoint-verification.json)。

Caddy 回归实际加载完整生产配置树，只将监听、上游、静态目录和 admin 设置换为本地夹具。它验证六个 GET/HEAD console 场景的方法、查询与 Cookie 透传，三个相似/子路径仍落静态站，三个既有后台路径及公开首页归属正确。NewAPI 的实际 302 跳转继续由既有 [Go 路由回归](../console-redirect/run.json) 与浏览器记录保护。

## 浏览器复核

本次使用最终生产前端嵌入真实 NewAPI 构建，再通过受管隔离预览检查受影响页面。Chrome 中六项复核均通过，详见 [浏览器结果](browser-verification.json)：顶部 About 链接正常显示内容；数据仪表盘开关即时启停刷新间隔和时间粒度，恢复开关后两项重新可用；桌面布局无裁切；`/console` 跳转至 `/dashboard/overview` 并保留管理员会话；Canvas 设置显示已保存配置、授权开关与独立数据库/共用钱包说明。开关草稿已恢复原值。

主站、Canvas、供应商夹具和初始化实例就绪接口均返回 200，真实登录与会话刷新 smoke 通过，见 [最终运行记录](../local/20261208T045828Z-qlp4ghy9/summary.json)。核对完成后执行 `sites-preview stop`，CLI 确认预览停止。最后再次对照类型检查的 2,139 个文件和生产构建的 2,173 个文件，源码无差异，见 [源码一致性记录](final-source-verification.json)。

首次预览启动遇到 Go 模块缓存所在 tmpfs 已满，迁移缓存到工作目录后，冷构建超过原 240 秒时限。验收脚本只将两个编译命令的时限改为 600 秒，再用 `--resume-latest --refresh-build --prepare-only` 完成预编译；服务就绪时限保持原值，隔离 fixture 恢复时未重新灌入数据。失败日志、恢复过程和最终成功状态见 [启动记录](preview-startup.json)。

## 交付与部署

官方 NewAPI 最新提交再次在线核对，仍为 `6e40d9a639ff048ac4e0ac6634b724a8c16215cb`；此前 26 个提交的取舍继续有效。Canvas 固定源码仍为 `JerryMouseZ/canvas-studio@f45b663b691dec819b32b8b990b51386fac42f18`，原版已有所需独立部署和主站关联协议。

主站后台入口为 **系统设置 → 身份验证 → 画布分站**，路径 `/system-settings/auth/canvas`。正式发布需将本次 Caddy 补丁同步到主站实际代理配置。分站部署命令、独立数据库迁移、共享密钥、加密密钥、对象存储和正式双域名验收均已写入部署说明。

UI 调整按原要求交付 [简化方案](../../../../upgrade/ui-simplification-review-20261208.md)：优先收拢公共导航、用户管理直达专属定价、刷新保留定价子页与用户，再处理 Key 复制和钱包入口。该方案与本次必须完成的缺陷修复分别记录。
