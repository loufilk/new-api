# UI 全页面覆盖清单

源码注册 87 个路由；排除 3 个 layout 和 19 个跳转入口后，共 65 个页面模板。展开 54 个分区、48 篇指南和控制台错误类型后，共 159 个页面实例。

每页记录桌面/手机截图、实际点击、控制台错误、API 错误和布局溢出。普通功能页跳转登录、403、空白或通用失败页均不能记为功能通过。OAuth、初始化、MFA、恢复链接与付款详情使用独立有效状态。

角色：guest = 未登录；member = 普通用户；root = 超级管理员；agent = 有效 A07 代理。下表给出预期访问行为，真实结果由 browser-review.cjs 写入 evidence。

| 页面 | 主角色 | guest / member / root / agent | 入口与主要动作 | 必要数据 |
|---|---|---|---|---|
| `/forgot-password` | guest | page / page / page / page | 登录页找回密码；输入邮箱、返回登录、验证错误 | 本地邮件sink或仅表单验证 |
| `/oauth` | guest | page / page / page / page | 直接路由/返回流程；合法回调成功、取消/错误、过期state；外部依赖不可用须标记阻塞 | 真实或隔离本地OAuth/插件服务；失败态和成功态分开记录 |
| `/otp` | guest | page / page / page / page | 含MFA账号真实登录；选择安全验证方式、TOTP输入、返回登录 | users.mfa及真实登录challenge |
| `/reset` | guest | page / page / page / page | 密码恢复邮件链接；有效恢复确认、生成新密码结果与复制、返回登录 | records.reset_urls.reset；一次性真实恢复流程 |
| `/sign-in` | guest | page / redirect:dashboard / redirect:dashboard / redirect:dashboard | 公开导航登录入口；真实用户名密码登录、密码可见、注册/找回密码入口 | 真实QA账号 |
| `/sign-up` | guest | page / redirect:dashboard / redirect:dashboard / redirect:dashboard | 登录页注册链接；表单验证、密码可见、协议链接 | 允许注册，禁用邮件/验证码外部依赖 |
| `/user/reset` | guest | page / page / page / page | 旧密码恢复邮件链接；有效恢复确认、生成新密码结果与复制、返回登录 | records.reset_urls.reset_alias；一次性真实恢复流程 |
| `/401` | guest | page / page / page / page | 直接路由/返回流程；错误说明、返回首页/上一页、移动布局 | 真实backend及对应状态 |
| `/403` | guest | page / page / page / page | 直接路由/返回流程；错误说明、返回首页/上一页、移动布局 | 真实backend及对应状态 |
| `/404` | guest | page / page / page / page | 直接路由/返回流程；错误说明、返回首页/上一页、移动布局 | 真实backend及对应状态 |
| `/500` | guest | page / page / page / page | 直接路由/返回流程；错误说明、返回首页/上一页、移动布局 | 真实backend及对应状态 |
| `/503` | guest | page / page / page / page | 直接路由/返回流程；错误说明、返回首页/上一页、移动布局 | 真实backend及对应状态 |
| `/account-pool` | member | sign-in / page / page / page | 个人侧栏账户池；列表、创建/邀请对话框、成员及用量 | account_pool_enabled=true及成员fixture |
| `/affiliate` | member | sign-in / page / page / page | 个人侧栏邀请奖励；邀请链接复制、奖励/被邀请列表 | 邀请关系与奖励样本 |
| `/agent-platform/finance` | root | sign-in / forbidden / page / forbidden | 管理侧栏代理管理；代理、订单、退款/提现记录、筛选和详情 | A07代理/订单/账务fixture |
| `/agent-platform` | agent | sign-in / forbidden / redirect:finance / page | 代理侧栏概览；概览、账单提醒、商品/兑换码流程入口 | active A07 agent及销售/结算权限 |
| `/canvas-link` | member | sign-in / page / page / page | 画布分站登录回调；明确授权、取消、原始state、失败/重试、真实回调 | Canvas已配置并启动，真实跨站登录 |
| `/channel-status` | member | sign-in / page / page / page | 监控页我的分组状态；分组筛选、历史时间、刷新 | 分组可见channel及状态样本 |
| `/channels` | root | sign-in / forbidden / page / forbidden | 管理侧栏渠道；搜索筛选、添加/编辑抽屉、模型/密钥菜单 | 模拟上游channel；不调用真实收费API |
| `/dashboard/overview` | member | sign-in / page / page / page | 常用侧栏概览/分析与页内分区；日期/模型筛选、图表设置、标签、刷新 | 真实usage统计样本 |
| `/dashboard/models` | member | sign-in / page / page / page | 常用侧栏概览/分析与页内分区；日期/模型筛选、图表设置、标签、刷新 | 真实usage统计样本 |
| `/dashboard/flow` | member | sign-in / page / page / page | 常用侧栏概览/分析与页内分区；日期/模型筛选、图表设置、标签、刷新 | 真实usage统计样本 |
| `/dashboard/users` | root | sign-in / forbidden / page / forbidden | 常用侧栏概览/分析与页内分区；日期/模型筛选、图表设置、标签、刷新 | 真实usage统计样本 |
| `/errors/unauthorized` | member | sign-in / page / page / page | 直接路由/返回流程；错误说明、返回首页/上一页、移动布局 | 真实backend及对应状态 |
| `/errors/forbidden` | member | sign-in / page / page / page | 直接路由/返回流程；错误说明、返回首页/上一页、移动布局 | 真实backend及对应状态 |
| `/errors/not-found` | member | sign-in / page / page / page | 直接路由/返回流程；错误说明、返回首页/上一页、移动布局 | 真实backend及对应状态 |
| `/errors/internal-server-error` | member | sign-in / page / page / page | 直接路由/返回流程；错误说明、返回首页/上一页、移动布局 | 真实backend及对应状态 |
| `/errors/maintenance-error` | member | sign-in / page / page / page | 直接路由/返回流程；错误说明、返回首页/上一页、移动布局 | 真实backend及对应状态 |
| `/image` | member | sign-in / page / page / page | 聊天侧栏图片生成；模型选择、尺寸/数量参数、历史、预览 | 图片模型及本地模拟上游 |
| `/invoice` | member | sign-in / page / page / page | 个人侧栏发票中心；抬头、充值记录选择、申请、详情 | 开启发票中心及可申请topup/profile/invoice |
| `/invoice-management` | root | sign-in / forbidden / page / forbidden | 管理侧栏发票管理；申请筛选、详情、认领/拒绝对话框 | 有效申请及管理员权限 |
| `/keys` | member | sign-in / page / page / page | 常用侧栏API密钥；搜索、创建/编辑、分组/模型选择、诊断、额度查看 | 本人API key及模型可用路由 |
| `/model-management/metadata` | root | sign-in / forbidden / page / forbidden | 管理侧栏模型管理；分区导航、搜索、添加/编辑、详情、关联配置 | 模型metadata/vendor/deployment fixture |
| `/model-management/vendors` | root | sign-in / forbidden / page / forbidden | 管理侧栏模型管理；分区导航、搜索、添加/编辑、详情、关联配置 | 模型metadata/vendor/deployment fixture |
| `/model-management/deployments` | root | sign-in / forbidden / page / forbidden | 管理侧栏模型管理；分区导航、搜索、添加/编辑、详情、关联配置 | 模型metadata/vendor/deployment fixture |
| `/oauth/plugin/$key/callback` | member | sign-in / page / page / page | 直接路由/返回流程；合法回调成功、取消/错误、过期state；外部依赖不可用须标记阻塞 | 真实或隔离本地OAuth/插件服务；失败态和成功态分开记录 |
| `/partner-application-management` | root | sign-in / forbidden / page / forbidden | 管理侧栏合作申请管理；筛选、申请详情、审核对话框 | 申请fixture及root权限 |
| `/partner-applications` | member | sign-in / page / page / page | 个人侧栏合作申请；申请列表、创建/编辑、详情 | 本人合作申请及配置 |
| `/playground` | member | sign-in / page / page / page | 聊天侧栏文本生成；模型/参数、消息输入、会话历史、模拟流式回复 | 文本模型及本地模拟上游 |
| `/profile` | member | sign-in / page / page / page | 个人侧栏个人资料；资料、显示名称/邮箱表单、偏好/导航设置 | 真实已登录账号 |
| `/redemption-codes` | root | sign-in / forbidden / page / page | 管理/代理侧栏兑换码；列表、搜索、生成对话框、详情、代理center/records | root及active代理，有兑换码/订单 |
| `/request-processing` | root | sign-in / forbidden / page / forbidden | 管理侧栏请求处理；规则列表、新建/编辑、匹配条件、预览 | 请求处理规则fixture |
| `/security` | member | sign-in / page / page / page | 个人侧栏安全与访问；密码、绑定、会话、MFA/Passkey入口 | 真实session；外部绑定为依赖场景 |
| `/subscriptions` | root | sign-in / forbidden / page / forbidden | 管理侧栏订阅；套餐列表、创建/编辑、分配/订单对话框 | 有效套餐和订单fixture |
| `/support` | member | sign-in / page / page / page | 个人侧栏支持中心；工单搜索筛选、新工单、详情/消息、附件控件 | 本人和管理员可见工单/留言 |
| `/system-info` | root | sign-in / forbidden / page / forbidden | 管理侧栏系统信息；版本/状态、连接池等诊断、刷新 | 真实候选backend |
| `/system-settings/auth/basic-auth` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/auth/oauth` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/auth/passkey` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/auth/bot-protection` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/auth/canvas` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/auth/custom-oauth` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/billing/speed` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/billing/quota` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/billing/currency` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/billing/model-pricing` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/billing/group-pricing` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/billing/payment` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/billing/new-user-benefit` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/billing/checkin` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/content/support-email` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/content/account-pool` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/content/dashboard` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/content/announcements` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/content/api-info` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/content/faq` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/content/uptime-kuma` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/content/drawing` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/models/global` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/models/gemini` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/models/claude` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/models/grok` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/models/model-deployment` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/operations/behavior` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/operations/alerts` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/operations/email` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/operations/worker` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/operations/logs` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/operations/performance` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/operations/update-checker` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/request-policies/filtering` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/request-policies/routing` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/request-policies/health` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/security/rate-limit` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/security/ssrf` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/security/token-limits` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/site/system-info` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/site/notice` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/site/header-navigation` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/system-settings/site/sidebar-modules` | root | sign-in / forbidden / page / forbidden | 系统设置分组侧栏；展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局 | root session与真实系统配置 |
| `/task-plugins` | root | sign-in / forbidden / page / forbidden | 管理侧栏插件；插件列表、安装/配置对话框、详情 | 本地插件定义；外部OAuth另列 |
| `/usage-logs/common` | member | sign-in / page / page / page | 常用侧栏用量/任务日志；时间/模型筛选、分页、详情、复制 | 本人及管理员日志/task样本 |
| `/usage-logs/drawing` | member | sign-in / page / page / page | 常用侧栏用量/任务日志；时间/模型筛选、分页、详情、复制 | 本人及管理员日志/task样本 |
| `/usage-logs/task` | member | sign-in / page / page / page | 常用侧栏用量/任务日志；时间/模型筛选、分页、详情、复制 | 本人及管理员日志/task样本 |
| `/usage-logs/audit` | member | sign-in / page / page / page | 常用侧栏审计日志；类型/日期筛选、分页、详情 | 本人/管理员audit样本 |
| `/users` | root | sign-in / forbidden / page / forbidden | 直接路由/返回流程；页面状态、导航、可见操作 | 真实backend及对应状态 |
| `/wallet` | member | sign-in / page / page / page | 直接路由/返回流程；页面状态、导航、可见操作 | 真实backend及对应状态 |
| `/about` | guest | page / page / page / page | 公开顶部关于入口；打开关于内容、未配置状态、顶部导航、移动菜单 | 真实 /api/about 配置或未配置响应 |
| `/agent-pay/$publicID` | guest | page / page / page / page | 代理生成的公开付款链接；订单详情、状态、复制信息、支付入口状态 | records.payment_url含token fragment |
| `/health` | guest | page / page / page / page | 公开页状态导航；时间范围、筛选、刷新间隔、状态详情 | 公开monitor与历史样本 |
| `/help/api` | guest | page / page / page / page | 帮助中心API参考；搜索、分类、方法详情、代码示例复制 | 内置API内容 |
| `/help/guides/anthropic-sdk` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/authentication` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/billing` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/cc-switch` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/cherry-studio` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/claude-code` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/cline-roo` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/codex-cli` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/compatibility` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/console-tour` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/function-calling` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/immersive-translate` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/openai-sdk` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/cc-switch-common` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/cc-switch-claude-code` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/cc-switch-codex` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/cc-switch-codex-app` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/cc-switch-claude-desktop` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/cc-switch-usage` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/cc-switch-cli` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/cli-environment` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/kimi-code` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/grok-build` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/opencode` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/openclaw` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/hermes-agent` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/desktop-overview` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/claude-desktop` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/workbuddy` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/aionui` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/all-api-hub` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/gpt-claude-code` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/deepseek-claude-code` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/deepseek-codex` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/images-overview` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/gemini-images` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/openai-images` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/faq` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/faq-claude-code` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/faq-codex` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/faq-gemini` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/cli-cache-fix` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/terms-and-policies` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/playground` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/quick-start` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/streaming` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/troubleshooting` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help/guides/vision` | guest | page / page / page / page | 帮助中心分类/搜索/指南侧栏；目录跳转、代码复制、前后文导航、移动菜单 | 内置指南内容 |
| `/help` | guest | page / page / page / page | 公开页帮助导航；搜索、分类、打开指南 | 内置帮助内容 |
| `/help/integrations` | guest | page / page / page / page | 帮助中心接入向导；平台选择、步骤前进/后退、复制配置 | 内置集成内容 |
| `/` | guest | page / redirect:dashboard / redirect:dashboard / redirect:dashboard | 首页导航；导航、登录、价格入口、主题、移动菜单 | 公开系统配置 |
| `/oauth/$provider` | guest | page / page / page / page | 直接路由/返回流程；合法回调成功、取消/错误、过期state；外部依赖不可用须标记阻塞 | 真实或隔离本地OAuth/插件服务；失败态和成功态分开记录 |
| `/pricing/$modelId` | guest | page / page / page / page | 价格表模型卡片；规格、价目、示例、复制、返回 | records.model_id为有效模型名称 |
| `/pricing` | guest | page / page / page / page | 公开页模型价格导航；搜索、提供商筛选、排序、模型详情 | 启用公开模型定价，有有效模型 |
| `/privacy-policy` | guest | page / page / page / page | 登录/注册协议链接；阅读、站点导航、返回 | legal.privacy_policy已配置 |
| `/rankings` | guest | page / page / page / page | 公开页榜单导航；榜单类型、时间范围、展开详情 | 有效统计样本 |
| `/setup` | guest | page / page / page / page | 未初始化站点；初始化向导各步骤、校验、前进/后退 | QA 同源 POST 切换至独立 speed_canvas_setup / Redis DB 2 实例 |
| `/user-agreement` | guest | page / page / page / page | 登录/注册协议链接；阅读、站点导航、返回 | legal.user_agreement已配置 |

## 跳转与文档交接入口

| 路径 | 类型 | 源码 |
|---|---|---|
| `/register` | redirect | `web/src/routes/(auth)/register.tsx` |
| `/agent-platform/claim` | redirect | `web/src/routes/_authenticated/agent-platform/claim.tsx` |
| `/agent-redemption` | redirect | `web/src/routes/_authenticated/agent-redemption/index.tsx` |
| `/dashboard` | redirect | `web/src/routes/_authenticated/dashboard/index.tsx` |
| `/intelligence` | redirect | `web/src/routes/_authenticated/intelligence/index.tsx` |
| `/model-management` | redirect | `web/src/routes/_authenticated/model-management/index.tsx` |
| `/partner-apply` | redirect | `web/src/routes/_authenticated/partner-apply.tsx` |
| `/partner` | redirect | `web/src/routes/_authenticated/partner.tsx` |
| `/system-settings/auth` | redirect | `web/src/routes/_authenticated/system-settings/auth/index.tsx` |
| `/system-settings/billing` | redirect | `web/src/routes/_authenticated/system-settings/billing/index.tsx` |
| `/system-settings/content` | redirect | `web/src/routes/_authenticated/system-settings/content/index.tsx` |
| `/system-settings` | redirect | `web/src/routes/_authenticated/system-settings/index.tsx` |
| `/system-settings/models` | redirect | `web/src/routes/_authenticated/system-settings/models/index.tsx` |
| `/system-settings/operations` | redirect | `web/src/routes/_authenticated/system-settings/operations/index.tsx` |
| `/system-settings/request-policies` | redirect | `web/src/routes/_authenticated/system-settings/request-policies/index.tsx` |
| `/system-settings/security` | redirect | `web/src/routes/_authenticated/system-settings/security/index.tsx` |
| `/system-settings/site` | redirect | `web/src/routes/_authenticated/system-settings/site/index.tsx` |
| `/usage-logs` | redirect | `web/src/routes/_authenticated/usage-logs/index.tsx` |
| `/model-monitor` | redirect | `web/src/routes/model-monitor/index.tsx` |
