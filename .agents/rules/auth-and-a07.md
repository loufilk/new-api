---
trigger: model_decision
description: "OWASP ASVS、认证会话、A07、钱包、支付与模块边界"
---

# 认证与 A07

## 认证与会话

所有认证/凭证/会话前后端改动与审查 (注册、登录/登出、改密/找回、邮箱验证、MFA/TOTP、WebAuthn/Passkeys、Google OAuth/OIDC、绑定/解绑、Session、JWT、API Key、PAT、画布凭证交换、Casbin `service/authz/` 及敏感重认证) 必遵最新版稳定 [OWASP ASVS](https://owasp.org/www-project-application-security-verification-standard/)（基线 5.0.0） 及 Auth/Session/Password/MFA/OAuth/CSRF Cheat Sheet。

改动前先读 [Authentication](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html) 与 [Session Management](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)，按需读 Password Storage、Forgot Password、MFA、OAuth、CSRF，明确适用控制。凭证须安全存储和传输，执行协议校验及会话失效。未满足或未验证时禁称合规或完成。

1. **服务端强控**：禁以旧代码为由沿用不安全模式；前端校验禁替服务端鉴权，找回或备选登录路径禁绕过认证强度。
2. **核心控制**：
   - **防枚举与爆破**：探测、登录、验证码与找回接口必配防枚举响应与限频/锁定。
   - **CSRF 与来源**：状态变更必验 CSRF 与 `Origin`/`Referer` (缺或错返 `AUTH_ORIGIN_FORBIDDEN`)。
   - **防重放与单次挑战码**：OAuth state/nonce、WebAuthn challenge、验证码、画布交换码等须短有效期且单次消费。
   - **会话轮换与重认证**：登录/提权/改密后轮换旧会话；解绑/改密/MFA 变更必服务端重认证。
3. **审计脱敏**：记录排查非密上下文，**禁记**密码、验证码、恢复码、私钥及可重放令牌。
4. **测试与 PR**：覆盖失败/过期/重放/绕过单测；PR 写明 **ASVS 版本、条款 ID、验证结果与差距**。

## A07 与钱包 (`/api/agent-platform/simple/*`)

- **必留与扩展边界**：保智能密钥路由、工单私有附件、账号池、Google 登录、钱包与返利划转 (`/api/user/aff_transfer` + `Idempotency-Key`)、拦截器修复与财务护栏。
- 仅 `main.go`, `bin/no-agent-fixture/main.go`, `{,modules/}chuanapi/` 可导 `chuanapi`; 核心禁硬编码品牌域名. `chuanapi/register.go` 仅导 `fmt`/`extension`/`pkg/moneyport`/`modules/chuanapi/*`; `modules/canvaslink/` 仅 `main.go` 导, 禁导 `controller`/`service`/`router`/`relay`; `/v1/images/tasks` 归 `modules/imagegen/`. `modules/chuanapi/{wallet,affiliate}` 经 `pkg/moneyport` (禁 `WalletFunding`/商业 `pkg/billingexpr`, `RegisterScoped`/`RouteScopes` 禁裸 `Group("/api")`); `controller/topup*.go`、`router/payment_routes.go` 的 Waffo/Pancake/`GetTopUpInfo` 经 `pkg/paymentcore`; 前端仅 `web/src/extensions/chuanapi/`/`bootstrap.ts` 导 `@/extensions/chuanapi`, help/wallet/payment 懒加载 `lazy-pages.tsx`.
- **禁恢复**：旧代理 `budget`/`procurement`/`campaign`/`claim` 路由与旧授权页 (旧表/代码仅供 A07 依赖及 fail-closed 预检)。
- **线下先行**：禁抹负债或改流水过预检；**先线下退款**再作废未用兑换码，**先线下打款**再登记扣可提现余额；**禁自动打款/退款**。
