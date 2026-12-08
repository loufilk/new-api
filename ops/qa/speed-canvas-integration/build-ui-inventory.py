#!/usr/bin/env python3
"""Materialize every registered UI page; this generator does not start tests."""
from collections import Counter
from pathlib import Path
import json
import re

ROOT = Path(__file__).resolve().parents[3]
DEST = Path(__file__).resolve().parent
ROUTES = ROOT / 'web/src/routes'
FEATURES = ROOT / 'web/src/features'
ROLES = ['guest', 'member', 'root', 'agent']

ADMIN_PATHS = {
    '/channels', '/users', '/subscriptions', '/system-info', '/task-plugins',
    '/request-processing', '/invoice-management', '/partner-application-management',
    '/agent-platform/finance', '/dashboard/users',
}
PUBLIC_AUTH = {'/sign-in', '/sign-up', '/forgot-password', '/reset', '/user/reset', '/otp'}
CALLBACKS = {'/oauth', '/oauth/$provider', '/oauth/plugin/$key/callback'}
ERROR_IDS = ['unauthorized', 'forbidden', 'not-found', 'internal-server-error', 'maintenance-error']

# Actions are reviewed in the real browser; mutable financial actions remain in
# the isolated fixture, with external payment handoff kept explicit.
ACTIONS = {
    '/': ('首页导航', '导航、登录、价格入口、主题、移动菜单', '公开系统配置'),
    '/about': ('公开顶部关于入口', '打开关于内容、未配置状态、顶部导航、移动菜单', '真实 /api/about 配置或未配置响应'),
    '/sign-in': ('公开导航登录入口', '真实用户名密码登录、密码可见、注册/找回密码入口', '真实QA账号'),
    '/sign-up': ('登录页注册链接', '表单验证、密码可见、协议链接', '允许注册，禁用邮件/验证码外部依赖'),
    '/forgot-password': ('登录页找回密码', '输入邮箱、返回登录、验证错误', '本地邮件sink或仅表单验证'),
    '/reset': ('密码恢复邮件链接', '有效恢复确认、生成新密码结果与复制、返回登录', 'records.reset_urls.reset；一次性真实恢复流程'),
    '/user/reset': ('旧密码恢复邮件链接', '有效恢复确认、生成新密码结果与复制、返回登录', 'records.reset_urls.reset_alias；一次性真实恢复流程'),
    '/otp': ('含MFA账号真实登录', '选择安全验证方式、TOTP输入、返回登录', 'users.mfa及真实登录challenge'),
    '/agent-pay/$publicID': ('代理生成的公开付款链接', '订单详情、状态、复制信息、支付入口状态', 'records.payment_url含token fragment'),
    '/health': ('公开页状态导航', '时间范围、筛选、刷新间隔、状态详情', '公开monitor与历史样本'),
    '/help': ('公开页帮助导航', '搜索、分类、打开指南', '内置帮助内容'),
    '/help/api': ('帮助中心API参考', '搜索、分类、方法详情、代码示例复制', '内置API内容'),
    '/help/integrations': ('帮助中心接入向导', '平台选择、步骤前进/后退、复制配置', '内置集成内容'),
    '/pricing': ('公开页模型价格导航', '搜索、提供商筛选、排序、模型详情', '启用公开模型定价，有有效模型'),
    '/pricing/$modelId': ('价格表模型卡片', '规格、价目、示例、复制、返回', 'records.model_id为有效模型名称'),
    '/rankings': ('公开页榜单导航', '榜单类型、时间范围、展开详情', '有效统计样本'),
    '/privacy-policy': ('登录/注册协议链接', '阅读、站点导航、返回', 'legal.privacy_policy已配置'),
    '/user-agreement': ('登录/注册协议链接', '阅读、站点导航、返回', 'legal.user_agreement已配置'),
    '/account-pool': ('个人侧栏账户池', '列表、创建/邀请对话框、成员及用量', 'account_pool_enabled=true及成员fixture'),
    '/affiliate': ('个人侧栏邀请奖励', '邀请链接复制、奖励/被邀请列表', '邀请关系与奖励样本'),
    '/agent-platform': ('代理侧栏概览', '概览、账单提醒、商品/兑换码流程入口', 'active A07 agent及销售/结算权限'),
    '/agent-platform/finance': ('管理侧栏代理管理', '代理、订单、退款/提现记录、筛选和详情', 'A07代理/订单/账务fixture'),
    '/channel-status': ('监控页我的分组状态', '分组筛选、历史时间、刷新', '分组可见channel及状态样本'),
    '/channels': ('管理侧栏渠道', '搜索筛选、添加/编辑抽屉、模型/密钥菜单', '模拟上游channel；不调用真实收费API'),
    '/canvas-link': ('画布分站登录回调', '明确授权、取消、原始state、失败/重试、真实回调', 'Canvas已配置并启动，真实跨站登录'),
    '/image': ('聊天侧栏图片生成', '模型选择、尺寸/数量参数、历史、预览', '图片模型及本地模拟上游'),
    '/invoice': ('个人侧栏发票中心', '抬头、充值记录选择、申请、详情', '开启发票中心及可申请topup/profile/invoice'),
    '/invoice-management': ('管理侧栏发票管理', '申请筛选、详情、认领/拒绝对话框', '有效申请及管理员权限'),
    '/keys': ('常用侧栏API密钥', '搜索、创建/编辑、分组/模型选择、诊断、额度查看', '本人API key及模型可用路由'),
    '/partner-applications': ('个人侧栏合作申请', '申请列表、创建/编辑、详情', '本人合作申请及配置'),
    '/partner-application-management': ('管理侧栏合作申请管理', '筛选、申请详情、审核对话框', '申请fixture及root权限'),
    '/playground': ('聊天侧栏文本生成', '模型/参数、消息输入、会话历史、模拟流式回复', '文本模型及本地模拟上游'),
    '/profile': ('个人侧栏个人资料', '资料、显示名称/邮箱表单、偏好/导航设置', '真实已登录账号'),
    '/redemption-codes': ('管理/代理侧栏兑换码', '列表、搜索、生成对话框、详情、代理center/records', 'root及active代理，有兑换码/订单'),
    '/request-processing': ('管理侧栏请求处理', '规则列表、新建/编辑、匹配条件、预览', '请求处理规则fixture'),
    '/security': ('个人侧栏安全与访问', '密码、绑定、会话、MFA/Passkey入口', '真实session；外部绑定为依赖场景'),
    '/subscriptions': ('管理侧栏订阅', '套餐列表、创建/编辑、分配/订单对话框', '有效套餐和订单fixture'),
    '/support': ('个人侧栏支持中心', '工单搜索筛选、新工单、详情/消息、附件控件', '本人和管理员可见工单/留言'),
    '/system-info': ('管理侧栏系统信息', '版本/状态、连接池等诊断、刷新', '真实候选backend'),
    '/task-plugins': ('管理侧栏插件', '插件列表、安装/配置对话框、详情', '本地插件定义；外部OAuth另列'),
    '/usage-logs/audit': ('常用侧栏审计日志', '类型/日期筛选、分页、详情', '本人/管理员audit样本'),
    '/setup': ('未初始化站点', '初始化向导各步骤、校验、前进/后退', 'QA 同源 POST 切换至独立 speed_canvas_setup / Redis DB 2 实例'),
}

def route_path(value):
    value = re.sub(r'/\([^/]+\)', '', value).replace('/_authenticated', '')
    return value.rstrip('/') or '/'

def role_matrix(path, authenticated):
    if path == '/agent-platform':
        return {'guest': 'sign-in', 'member': 'forbidden', 'root': 'redirect:finance', 'agent': 'page'}
    if path == '/redemption-codes':
        return {'guest': 'sign-in', 'member': 'forbidden', 'root': 'page', 'agent': 'page'}
    if path in ADMIN_PATHS or path.startswith(('/system-settings/', '/model-management/')):
        return {'guest': 'sign-in', 'member': 'forbidden', 'root': 'page', 'agent': 'forbidden'}
    if path in {'/', '/sign-in', '/sign-up'}:
        return {'guest': 'page', 'member': 'redirect:dashboard', 'root': 'redirect:dashboard', 'agent': 'redirect:dashboard'}
    if authenticated:
        return {'guest': 'sign-in', 'member': 'page', 'root': 'page', 'agent': 'page'}
    return {role: 'page' for role in ROLES}

routes = []
for source in sorted(ROUTES.rglob('*.tsx')):
    text = source.read_text()
    match = re.search(r"createFileRoute\(\s*['\"]([^'\"]+)", text)
    if not match:
        continue
    route_id = match.group(1)
    routes.append({'route_id': route_id, 'path': route_path(route_id), 'source': str(source.relative_to(ROOT)),
                   'component': bool(re.search(r'\bcomponent:', text)), 'layout': source.name == 'route.tsx'})

sections = {}
for source in sorted(FEATURES.rglob('section-registry.tsx')):
    directory = str(source.parent.relative_to(FEATURES))
    prefix = '/model-management' if directory == 'models' else '/' + directory
    sections[prefix] = re.findall(r"\bid:\s*'([^']+)'", source.read_text())
guides = []
for source in sorted((ROOT / 'web/src/extensions/chuanapi/help/content/guides').glob('*.ts')):
    guides.extend(re.findall(r"slug:\s*'([^']+)'", source.read_text()))

pages = []
redirects = []
for route in routes:
    if route['layout']:
        continue
    if not route['component']:
        redirects.append({**route, 'kind': 'document-handoff' if route['path'] == '/about' else 'redirect'})
        continue
    template = route['path']
    expanded = [template]
    if template.endswith('/$section'):
        prefix = template.rsplit('/', 1)[0]
        expanded = [prefix + '/' + section for section in sections[prefix]]
    elif template == '/help/guides/$slug':
        expanded = ['/help/guides/' + slug for slug in guides]
    elif template == '/errors/$error':
        expanded = ['/errors/' + slug for slug in ERROR_IDS]
    for path in expanded:
        matrix = role_matrix(path, '/_authenticated' in route['route_id'])
        category = 'console' if '/_authenticated' in route['route_id'] else 'public'
        if path.startswith('/system-settings/'):
            category = 'settings'
            entry, action, dependencies = '系统设置分组侧栏', '展开分区、表单/下拉/编辑对话框、保存按钮状态、移动布局', 'root session与真实系统配置'
        elif path.startswith('/help/guides/'):
            category = 'guide'
            entry, action, dependencies = '帮助中心分类/搜索/指南侧栏', '目录跳转、代码复制、前后文导航、移动菜单', '内置指南内容'
        elif path.startswith('/dashboard/'):
            entry, action, dependencies = '常用侧栏概览/分析与页内分区', '日期/模型筛选、图表设置、标签、刷新', '真实usage统计样本'
        elif path.startswith('/model-management/'):
            entry, action, dependencies = '管理侧栏模型管理', '分区导航、搜索、添加/编辑、详情、关联配置', '模型metadata/vendor/deployment fixture'
        elif path.startswith('/usage-logs/'):
            entry, action, dependencies = ACTIONS.get(path, ('常用侧栏用量/任务日志', '时间/模型筛选、分页、详情、复制', '本人及管理员日志/task样本'))
        else:
            entry, action, dependencies = ACTIONS.get(template, ('直接路由/返回流程', '页面状态、导航、可见操作', '真实backend及对应状态'))
        if template in CALLBACKS:
            category = 'protocol'
            dependencies = '真实或隔离本地OAuth/插件服务；失败态和成功态分开记录'
            action = '合法回调成功、取消/错误、过期state；外部依赖不可用须标记阻塞'
        elif path in {'/401', '/403', '/404', '/500', '/503'} or path.startswith('/errors/'):
            category = 'error'
            action = '错误说明、返回首页/上一页、移动布局'
        elif path == '/setup':
            category = 'setup'
        review_roles = [role for role in ['guest', 'member', 'root', 'agent'] if matrix[role] == 'page']
        primary = 'root' if category == 'settings' or matrix.get('member') == 'forbidden' else review_roles[0]
        if path == '/agent-platform':
            primary = 'agent'
        pages.append({
            'id': f'page-{len(pages)+1:03d}', 'path': path, 'template': template,
            'source': route['source'], 'category': category, 'entry': entry,
            'actions': action, 'dependencies': dependencies, 'primary_role': primary,
            'access': matrix, 'state': 'pending',
        })

summary = {
    'route_files': len(list(ROUTES.rglob('*.tsx'))),
    'registered_routes': len(routes),
    'layouts_excluded': sum(route['layout'] for route in routes),
    'redirects_excluded': len(redirects),
    'page_templates': sum(route['component'] and not route['layout'] for route in routes),
    'section_groups': len(sections), 'section_pages': sum(map(len, sections.values())),
    'settings_pages': sum(len(value) for key, value in sections.items() if key.startswith('/system-settings/')),
    'guide_pages': len(guides), 'concrete_pages': len(pages),
    'categories': dict(Counter(page['category'] for page in pages)),
    'primary_roles': dict(Counter(page['primary_role'] for page in pages)),
}
payload = {'schema_version': 1, 'summary': summary, 'pages': pages, 'redirects': redirects}
DEST.mkdir(parents=True, exist_ok=True)
(DEST / 'ui-inventory.json').write_text(json.dumps(payload, ensure_ascii=False, indent=2) + '\n')
lines = [
    '# UI 全页面覆盖清单', '',
    f"源码注册 {summary['registered_routes']} 个路由；排除 {summary['layouts_excluded']} 个 layout 和 {summary['redirects_excluded']} 个跳转入口后，共 {summary['page_templates']} 个页面模板。展开 {summary['section_pages']} 个分区、{summary['guide_pages']} 篇指南和控制台错误类型后，共 {len(pages)} 个页面实例。", '',
    '每页记录桌面/手机截图、实际点击、控制台错误、API 错误和布局溢出。普通功能页跳转登录、403、空白或通用失败页均不能记为功能通过。OAuth、初始化、MFA、恢复链接与付款详情使用独立有效状态。', '',
    '角色：guest = 未登录；member = 普通用户；root = 超级管理员；agent = 有效 A07 代理。下表给出预期访问行为，真实结果由 browser-review.cjs 写入 evidence。', '',
    '| 页面 | 主角色 | guest / member / root / agent | 入口与主要动作 | 必要数据 |',
    '|---|---|---|---|---|',
]
for page in pages:
    access = ' / '.join(page['access'][role] for role in ROLES)
    lines.append(f"| `{page['path']}` | {page['primary_role']} | {access} | {page['entry']}；{page['actions']} | {page['dependencies']} |")
lines += ['', '## 跳转与文档交接入口', '', '| 路径 | 类型 | 源码 |', '|---|---|---|']
for route in redirects:
    lines.append(f"| `{route['path']}` | {route['kind']} | `{route['source']}` |")
(DEST / 'ui-inventory.md').write_text('\n'.join(lines) + '\n')
print(json.dumps(summary, ensure_ascii=False))
