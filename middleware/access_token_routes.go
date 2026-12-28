package middleware

import (
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
)

type accessTokenRuleKind int

const (
	// accessTokenRuleScope requires the token to carry scope.
	accessTokenRuleScope accessTokenRuleKind = iota + 1
	// accessTokenRuleAny accepts every valid scoped token; the handler applies
	// its own checks.
	accessTokenRuleAny
	// accessTokenRuleSession rejects every access token, legacy ones included.
	accessTokenRuleSession
)

type accessTokenRouteRule struct {
	kind  accessTokenRuleKind
	scope string
}

var (
	accessTokenAnyRule     = accessTokenRouteRule{kind: accessTokenRuleAny}
	accessTokenSessionRule = accessTokenRouteRule{kind: accessTokenRuleSession}
)

func accessTokenScopeRule(scope string) accessTokenRouteRule {
	return accessTokenRouteRule{kind: accessTokenRuleScope, scope: scope}
}

// accessTokenRouteRules declares the token rule of every dashboard route that
// is not guarded by RequirePermission, keyed by method and gin full path.
// Casbin-guarded routes declare themselves through
// DeclareAccessTokenPermissionRoute when they are registered.
var accessTokenRouteRules = map[string]accessTokenRouteRule{
	// Supplier contact and application records are browser-session-only.
	"GET /api/partner-applications/settings":          accessTokenSessionRule,
	"GET /api/partner-applications":                   accessTokenSessionRule,
	"POST /api/partner-applications":                  accessTokenSessionRule,
	"GET /api/partner-applications/:id":               accessTokenSessionRule,
	"POST /api/partner-applications/:id/cancel":       accessTokenSessionRule,
	"GET /api/admin/partner-applications/settings":    accessTokenSessionRule,
	"PUT /api/admin/partner-applications/settings":    accessTokenSessionRule,
	"GET /api/admin/partner-applications":             accessTokenSessionRule,
	"GET /api/admin/partner-applications/:id":         accessTokenSessionRule,
	"POST /api/admin/partner-applications/:id/review": accessTokenSessionRule,

	// Private customer invoice records and finance actions are session-only.
	"GET /api/invoice/config":                                 accessTokenSessionRule,
	"GET /api/invoice/summary":                                accessTokenSessionRule,
	"GET /api/invoice/orders":                                 accessTokenSessionRule,
	"GET /api/invoice/applications":                           accessTokenSessionRule,
	"GET /api/invoice/applications/:id":                       accessTokenSessionRule,
	"GET /api/invoice/applications/:id/document":              accessTokenSessionRule,
	"POST /api/invoice/applications":                          accessTokenSessionRule,
	"POST /api/invoice/applications/:id/cancel":               accessTokenSessionRule,
	"POST /api/invoice/applications/:id/fee/epay":             accessTokenSessionRule,
	"POST /api/invoice/applications/:id/fee/wallet":           accessTokenSessionRule,
	"GET /api/admin/invoice/settings":                         accessTokenSessionRule,
	"PUT /api/admin/invoice/settings":                         accessTokenSessionRule,
	"GET /api/admin/invoice/applications":                     accessTokenSessionRule,
	"GET /api/admin/invoice/applications/:id":                 accessTokenSessionRule,
	"GET /api/admin/invoice/applications/:id/document":        accessTokenSessionRule,
	"POST /api/admin/invoice/applications/:id/claim":          accessTokenSessionRule,
	"POST /api/admin/invoice/applications/:id/release":        accessTokenSessionRule,
	"POST /api/admin/invoice/applications/:id/reject":         accessTokenSessionRule,
	"POST /api/admin/invoice/applications/:id/issue":          accessTokenSessionRule,
	"POST /api/admin/invoice/applications/:id/reconciliation": accessTokenSessionRule,

	// Agent financial/business endpoints are browser-session-only. Declare their
	// existing deny-PAT boundary explicitly; these rules never grant token scopes.
	"GET /api/agent-platform/self":                              accessTokenSessionRule,
	"GET /api/agent-platform/simple/finance/agents":             accessTokenSessionRule,
	"GET /api/agent-platform/simple/finance/history/:kind":      accessTokenSessionRule,
	"POST /api/agent-platform/simple/finance/codes/:id/reveal":  accessTokenSessionRule,
	"POST /api/agent-platform/simple/finance/withdrawal":        accessTokenSessionRule,
	"POST /api/agent-platform/simple/finance/referral-transfer": accessTokenSessionRule,
	"POST /api/agent-platform/simple/finance/exit":              accessTokenSessionRule,
	"GET /api/agent-platform/simple/balance":                    accessTokenSessionRule,
	"GET /api/agent-platform/simple/codes":                      accessTokenSessionRule,
	"GET /api/agent-platform/simple/payment-fees":               accessTokenSessionRule,
	"GET /api/agent-platform/simple/payment-methods":            accessTokenSessionRule,
	"GET /api/agent-platform/simple/payment-orders":             accessTokenSessionRule,
	"POST /api/agent-platform/simple/codes":                     accessTokenSessionRule,
	"POST /api/agent-platform/simple/codes/:id/cancel":          accessTokenSessionRule,
	"POST /api/agent-platform/simple/finance/adjust":            accessTokenSessionRule,
	"POST /api/agent-platform/simple/finance/credit-limit":      accessTokenSessionRule,
	"POST /api/agent-platform/simple/finance/repayment":         accessTokenSessionRule,
	"POST /api/agent-platform/simple/finance/status":            accessTokenSessionRule,
	"POST /api/agent-platform/simple/payment":                   accessTokenSessionRule,
	"POST /api/agent-platform/simple/payment-fees":              accessTokenSessionRule,
	"POST /api/agent-platform/simple/payment/quote":             accessTokenSessionRule,
	"POST /api/agent-platform/simple/payment/refunds":           accessTokenSessionRule,
	"POST /api/agent-platform/simple/payment/transfer":          accessTokenSessionRule,
	"POST /api/agent-platform/simple/payment/withdrawals":       accessTokenSessionRule,
	"POST /api/agent-platform/simple/recharge":                  accessTokenSessionRule,
	"POST /api/agent-platform/simple/wallet-transfer":           accessTokenSessionRule,
	"GET /api/agent-platform/simple/reminders/unread":           accessTokenSessionRule,
	"POST /api/agent-platform/simple/reminders/acknowledge":     accessTokenSessionRule,

	// router/api-router.go: top level
	"GET /api/models":                     accessTokenScopeRule("profile:read"),
	"GET /api/status/test":                accessTokenScopeRule("log:read"),
	"GET /api/pricing":                    accessTokenAnyRule,
	"GET /api/perf-metrics/summary":       accessTokenAnyRule,
	"GET /api/perf-metrics":               accessTokenAnyRule,
	"GET /api/rankings":                   accessTokenAnyRule,
	"POST /api/oauth/state":               accessTokenSessionRule,
	"POST /api/oauth/email/bind/start":    accessTokenScopeRule("account_security:write"),
	"POST /api/oauth/email/bind/resend":   accessTokenScopeRule("account_security:write"),
	"POST /api/oauth/email/bind":          accessTokenScopeRule("account_security:write"),
	"POST /api/oauth/wechat/bind":         accessTokenScopeRule("account_security:write"),
	"POST /api/oauth/telegram/bind/start": accessTokenSessionRule,
	"GET /api/oauth/:provider":            accessTokenSessionRule,
	"GET /api/verify/methods":             accessTokenAnyRule,
	"POST /api/verify":                    accessTokenAnyRule,

	"GET /api/billing/speed/status":                   accessTokenScopeRule("billing:read"),
	"GET /api/billing/speed/mode":                     accessTokenScopeRule("billing:read"),
	"PUT /api/billing/speed/mode":                     accessTokenScopeRule("billing:write"),
	"GET /api/billing/speed/dead-letters":             accessTokenScopeRule("billing:read"),
	"POST /api/billing/speed/dead-letters/:id/replay": accessTokenScopeRule("billing:write"),
	"POST /api/billing/speed/failed/replay":           accessTokenScopeRule("billing:write"),

	// The USDT wallet is interactive. Do not grant scoped or legacy PATs
	// access to user order history, addresses, or checkout creation.
	"GET /api/user/usdt/options":             accessTokenSessionRule,
	"GET /api/user/usdt/orders":              accessTokenSessionRule,
	"GET /api/user/usdt/orders/:id":          accessTokenSessionRule,
	"GET /api/user/usdt/order-requests/:key": accessTokenSessionRule,
	"POST /api/user/usdt/orders":             accessTokenSessionRule,
	"GET /api/option/usdt":                   accessTokenSessionRule,
	"PUT /api/option/usdt":                   accessTokenSessionRule,

	// router/api-router.go: /api/user (self)
	"GET /api/user/sessions":                       accessTokenSessionRule,
	"DELETE /api/user/sessions/:sid":               accessTokenSessionRule,
	"POST /api/user/sessions/revoke-others":        accessTokenSessionRule,
	"GET /api/user/self/groups":                    accessTokenScopeRule("profile:read"),
	"GET /api/user/self":                           accessTokenScopeRule("profile:read"),
	"GET /api/user/public-model-line":              accessTokenScopeRule("profile:read"),
	"GET /api/user/models":                         accessTokenScopeRule("profile:read"),
	"PUT /api/user/self":                           accessTokenScopeRule("profile:write"),
	"DELETE /api/user/self":                        accessTokenScopeRule("account_security:write"),
	"GET /api/user/access_tokens":                  accessTokenSessionRule,
	"GET /api/user/access_tokens/catalog":          accessTokenSessionRule,
	"GET /api/user/access_tokens/scopes":           accessTokenSessionRule,
	"POST /api/user/access_tokens":                 accessTokenSessionRule,
	"PATCH /api/user/access_tokens/:id":            accessTokenSessionRule,
	"DELETE /api/user/access_tokens/:id":           accessTokenSessionRule,
	"DELETE /api/user/access_tokens/legacy":        accessTokenSessionRule,
	"GET /api/user/passkey":                        accessTokenScopeRule("account_security:read"),
	"POST /api/user/passkey/register/begin":        accessTokenScopeRule("account_security:write"),
	"POST /api/user/passkey/register/finish":       accessTokenScopeRule("account_security:write"),
	"POST /api/user/passkey/verify/begin":          accessTokenAnyRule,
	"POST /api/user/passkey/verify/finish":         accessTokenAnyRule,
	"DELETE /api/user/passkey":                     accessTokenScopeRule("account_security:write"),
	"GET /api/user/aff":                            accessTokenScopeRule("wallet:read"),
	"GET /api/user/topup/info":                     accessTokenScopeRule("wallet:read"),
	"GET /api/user/topup/self":                     accessTokenScopeRule("wallet:read"),
	"GET /api/user/topup/history":                  accessTokenScopeRule("wallet:read"),
	"GET /api/user/new-user-benefit":               accessTokenScopeRule("wallet:read"),
	"POST /api/user/new-user-benefit/pay":          accessTokenScopeRule("wallet:write"),
	"POST /api/user/new-user-benefit/recheck":      accessTokenScopeRule("wallet:write"),
	"POST /api/user/topup":                         accessTokenScopeRule("wallet:write"),
	"GET /api/user/pay/intents/:intent":            accessTokenScopeRule("wallet:read"),
	"POST /api/user/pay/intents/:intent":           accessTokenScopeRule("wallet:write"),
	"POST /api/user/pay":                           accessTokenScopeRule("wallet:write"),
	"POST /api/user/amount":                        accessTokenScopeRule("wallet:read"),
	"POST /api/user/stripe/pay":                    accessTokenScopeRule("wallet:write"),
	"POST /api/user/stripe/amount":                 accessTokenScopeRule("wallet:read"),
	"POST /api/user/creem/pay":                     accessTokenScopeRule("wallet:write"),
	"POST /api/user/waffo/amount":                  accessTokenScopeRule("wallet:read"),
	"POST /api/user/waffo/pay":                     accessTokenScopeRule("wallet:write"),
	"POST /api/user/waffo-pancake/amount":          accessTokenScopeRule("wallet:read"),
	"POST /api/user/waffo-pancake/pay":             accessTokenScopeRule("wallet:write"),
	"POST /api/user/aff_transfer":                  accessTokenScopeRule("wallet:write"),
	"PUT /api/user/setting":                        accessTokenScopeRule("profile:write"),
	"GET /api/user/2fa/status":                     accessTokenScopeRule("account_security:read"),
	"POST /api/user/2fa/setup":                     accessTokenScopeRule("account_security:write"),
	"POST /api/user/2fa/enable":                    accessTokenScopeRule("account_security:write"),
	"POST /api/user/2fa/disable":                   accessTokenScopeRule("account_security:write"),
	"POST /api/user/2fa/backup_codes":              accessTokenScopeRule("account_security:write"),
	"GET /api/user/checkin":                        accessTokenScopeRule("wallet:read"),
	"POST /api/user/checkin":                       accessTokenScopeRule("wallet:write"),
	"GET /api/user/oauth/bindings":                 accessTokenScopeRule("account_security:read"),
	"DELETE /api/user/oauth/bindings/:provider_id": accessTokenScopeRule("account_security:write"),
	"DELETE /api/user/bindings/google":             accessTokenSessionRule,

	// ChuanAPI routes retain host role and ownership checks in addition to scopes.
	"GET /api/user/self/email/verification": accessTokenScopeRule("account_security:write"),
	"GET /api/user/tokens/:id/models":       accessTokenScopeRule("api_key:read"),
	"POST /api/token/models":                accessTokenScopeRule("api_key:read"),
	"POST /api/option/group-rename":         accessTokenScopeRule("option:write"),
	"GET /api/user/wallet":                  accessTokenScopeRule("wallet:read"),
	"GET /api/user/wallet/ledger":           accessTokenScopeRule("wallet:read"),
	"GET /api/user/referral/rewards":        accessTokenScopeRule("wallet:read"),
	"GET /api/models/bonus_eligible/audits": accessTokenScopeRule("model:read"),
	"POST /api/models/bonus_eligible/batch": accessTokenScopeRule("model:write"),
	// Management PATs must not obtain inference access through the playground.
	"GET /api/user/playground/bootstrap":            accessTokenSessionRule,
	"POST /api/user/playground/chat":                accessTokenSessionRule,
	"GET /api/user/account-pool":                    accessTokenSessionRule,
	"GET /api/option/account-pool":                  accessTokenSessionRule,
	"GET /api/user/model-tests":                     accessTokenSessionRule,
	"GET /api/user/key-diagnostics/options":         accessTokenSessionRule,
	"GET /api/user/key-diagnostics/keys/:id/models": accessTokenSessionRule,
	"GET /api/user/key-diagnostics/runs":            accessTokenSessionRule,
	"POST /api/user/key-diagnostics/runs":           accessTokenSessionRule,
	"GET /api/user/key-diagnostics/runs/:id":        accessTokenSessionRule,
	"GET /api/user/model-tests/site":                accessTokenSessionRule,
	"GET /api/model-tests/settings":                 accessTokenSessionRule,
	"PUT /api/model-tests/settings":                 accessTokenSessionRule,
	"POST /api/user/model-tests/estimate":           accessTokenSessionRule,
	"POST /api/user/model-tests/runs":               accessTokenSessionRule,
	"GET /api/user/model-tests/runs/:id":            accessTokenSessionRule,
	"POST /api/user/model-tests/runs/:id/cancel":    accessTokenSessionRule,
	// Support has no dedicated PAT scope. Require login sessions rather than
	// grant ticket access through unrelated profile or user permissions.
	"GET /api/support/tickets":                                      accessTokenSessionRule,
	"POST /api/support/tickets":                                     accessTokenSessionRule,
	"GET /api/support/tickets/:id":                                  accessTokenSessionRule,
	"GET /api/support/tickets/:id/attachments/:attachment_id":       accessTokenSessionRule,
	"POST /api/support/tickets/:id/replies":                         accessTokenSessionRule,
	"POST /api/support/tickets/:id/read":                            accessTokenSessionRule,
	"POST /api/support/tickets/:id/read-observed":                   accessTokenSessionRule,
	"GET /api/admin/support/tickets":                                accessTokenSessionRule,
	"GET /api/admin/support/tickets/:id":                            accessTokenSessionRule,
	"GET /api/admin/support/tickets/:id/attachments/:attachment_id": accessTokenSessionRule,
	"POST /api/admin/support/tickets/:id/replies":                   accessTokenSessionRule,
	"POST /api/admin/support/tickets/:id/read":                      accessTokenSessionRule,
	"POST /api/admin/support/tickets/:id/read-observed":             accessTokenSessionRule,
	"PUT /api/admin/support/tickets/:id/status":                     accessTokenSessionRule,
	// Mail preferences, delivery configuration and outbox actions also require
	// sessions; explicitly deny both scoped and legacy PATs at authentication.
	"GET /api/support-email/preferences":        accessTokenSessionRule,
	"PUT /api/support-email/preferences":        accessTokenSessionRule,
	"GET /api/support-email/settings":           accessTokenSessionRule,
	"PUT /api/support-email/settings":           accessTokenSessionRule,
	"GET /api/support-email/outbox":             accessTokenSessionRule,
	"POST /api/support-email/outbox/:id/retry":  accessTokenSessionRule,
	"POST /api/support-email/outbox/:id/cancel": accessTokenSessionRule,

	// router/api-router.go: /api/user (admin)
	"GET /api/user/":                                   accessTokenScopeRule("user:read"),
	"GET /api/user/topup":                              accessTokenScopeRule("billing:read"),
	"POST /api/user/topup/complete":                    accessTokenScopeRule("billing:write"),
	"GET /api/user/search":                             accessTokenScopeRule("user:read"),
	"GET /api/user/:id/oauth/bindings":                 accessTokenScopeRule("user:read"),
	"DELETE /api/user/:id/oauth/bindings/:provider_id": accessTokenScopeRule("user:write"),
	"DELETE /api/user/:id/bindings/:binding_type":      accessTokenScopeRule("user:write"),
	"GET /api/user/:id":                                accessTokenScopeRule("user:read"),
	"POST /api/user/":                                  accessTokenScopeRule("user:write"),
	"POST /api/user/manage":                            accessTokenScopeRule("user:write"),
	"PUT /api/user/":                                   accessTokenScopeRule("user:write"),
	"DELETE /api/user/:id":                             accessTokenScopeRule("user:write"),
	"DELETE /api/user/:id/reset_passkey":               accessTokenScopeRule("user:write"),
	"GET /api/user/2fa/stats":                          accessTokenScopeRule("user:read"),
	"DELETE /api/user/:id/2fa":                         accessTokenScopeRule("user:write"),

	// router/api-router.go: /api/subscription
	"GET /api/subscription/plans":                                    accessTokenScopeRule("wallet:read"),
	"GET /api/subscription/self":                                     accessTokenScopeRule("wallet:read"),
	"PUT /api/subscription/self/preference":                          accessTokenScopeRule("wallet:write"),
	"POST /api/subscription/balance/pay":                             accessTokenScopeRule("wallet:write"),
	"POST /api/subscription/epay/pay":                                accessTokenScopeRule("wallet:write"),
	"POST /api/subscription/stripe/pay":                              accessTokenScopeRule("wallet:write"),
	"POST /api/subscription/creem/pay":                               accessTokenScopeRule("wallet:write"),
	"POST /api/subscription/waffo-pancake/pay":                       accessTokenScopeRule("wallet:write"),
	"GET /api/subscription/admin/plans":                              accessTokenScopeRule("billing:read"),
	"POST /api/subscription/admin/plans":                             accessTokenScopeRule("billing:write"),
	"PUT /api/subscription/admin/plans/:id":                          accessTokenScopeRule("billing:write"),
	"PATCH /api/subscription/admin/plans/:id":                        accessTokenScopeRule("billing:write"),
	"POST /api/subscription/admin/bind":                              accessTokenScopeRule("billing:write"),
	"POST /api/subscription/admin/plans/:id/subscriptions/reset":     accessTokenScopeRule("billing:write"),
	"GET /api/subscription/admin/users/:id/subscriptions":            accessTokenScopeRule("billing:read"),
	"POST /api/subscription/admin/users/:id/subscriptions":           accessTokenScopeRule("billing:write"),
	"POST /api/subscription/admin/users/:id/subscriptions/reset":     accessTokenScopeRule("billing:write"),
	"POST /api/subscription/admin/user_subscriptions/:id/invalidate": accessTokenScopeRule("billing:write"),
	"DELETE /api/subscription/admin/user_subscriptions/:id":          accessTokenScopeRule("billing:write"),

	// Canvas integration management is a browser-session-only settings flow.
	"GET /api/option/canvas-link":                accessTokenSessionRule,
	"PUT /api/option/canvas-link":                accessTokenSessionRule,
	"POST /api/option/canvas-link/rotate-secret": accessTokenSessionRule,

	// router/api-router.go: /api/option
	"GET /api/option/groups":                                     accessTokenSessionRule,
	"PUT /api/option/groups":                                     accessTokenSessionRule,
	"DELETE /api/option/groups":                                  accessTokenSessionRule,
	"PUT /api/option/groups/successor":                           accessTokenSessionRule,
	"GET /api/option/groups/transfers":                           accessTokenSessionRule,
	"GET /api/token/:id/transfer":                                accessTokenSessionRule,
	"POST /api/token/:id/transfer":                               accessTokenSessionRule,
	"PUT /api/option/groups/notice":                              accessTokenSessionRule,
	"PUT /api/option/groups/rates":                               accessTokenSessionRule,
	"GET /api/option/groups/accounts":                            accessTokenSessionRule,
	"PUT /api/option/groups/accounts/:user_id":                   accessTokenSessionRule,
	"GET /api/option/group-catalog/activity":                     accessTokenSessionRule,
	"GET /api/option/group-catalog":                              accessTokenSessionRule,
	"PATCH /api/option/group-catalog":                            accessTokenSessionRule,
	"GET /api/option/group-entitlements/:user_id":                accessTokenSessionRule,
	"PUT /api/option/group-entitlements/:user_id":                accessTokenSessionRule,
	"GET /api/option/":                                           accessTokenScopeRule("option:read"),
	"GET /api/option/public-model-lines":                         accessTokenScopeRule("option:read"),
	"PUT /api/option/public-model-lines":                         accessTokenScopeRule("option:write"),
	"GET /api/option/request_policy":                             accessTokenScopeRule("option:read"),
	"PATCH /api/option/request_policy":                           accessTokenScopeRule("option:write"),
	"PUT /api/option/":                                           accessTokenScopeRule("option:write"),
	"PUT /api/option/passkey/domains":                            accessTokenScopeRule("option:write"),
	"GET /api/option/model-square-order":                         accessTokenScopeRule("option:read"),
	"PATCH /api/option/model-square-order":                       accessTokenScopeRule("option:write"),
	"GET /api/option/model_pricing":                              accessTokenScopeRule("option:read"),
	"GET /api/option/user-group-pricing":                         accessTokenScopeRule("option:read"),
	"PUT /api/option/user-group-pricing":                         accessTokenScopeRule("option:write"),
	"GET /api/option/model_pricing/issues":                       accessTokenScopeRule("option:read"),
	"PATCH /api/option/model_pricing":                            accessTokenScopeRule("option:write"),
	"POST /api/option/model_pricing/convert":                     accessTokenScopeRule("option:read"),
	"POST /api/option/model_pricing/preview":                     accessTokenScopeRule("option:read"),
	"POST /api/option/payment_compliance":                        accessTokenSessionRule,
	"GET /api/option/new-user-benefit":                           accessTokenScopeRule("option:read"),
	"PUT /api/option/new-user-benefit":                           accessTokenScopeRule("option:write"),
	"GET /api/option/channel_affinity_cache":                     accessTokenScopeRule("option:read"),
	"DELETE /api/option/channel_affinity_cache":                  accessTokenScopeRule("option:write"),
	"POST /api/option/rest_model_ratio":                          accessTokenScopeRule("option:write"),
	"GET /api/option/waffo-pancake/catalog":                      accessTokenScopeRule("option:read"),
	"POST /api/option/waffo-pancake/pair":                        accessTokenScopeRule("option:write"),
	"POST /api/option/waffo-pancake/save":                        accessTokenScopeRule("option:write"),
	"POST /api/option/waffo-pancake/subscription-product":        accessTokenScopeRule("option:write"),
	"GET /api/option/waffo-pancake/subscription-product-options": accessTokenScopeRule("option:read"),

	// router/api-router.go: /api/custom-oauth-provider, /api/ratio_sync
	"POST /api/custom-oauth-provider/discovery": accessTokenScopeRule("option:write"),
	"GET /api/custom-oauth-provider/":           accessTokenScopeRule("option:read"),
	"GET /api/custom-oauth-provider/:id":        accessTokenScopeRule("option:read"),
	"POST /api/custom-oauth-provider/":          accessTokenScopeRule("option:write"),
	"PUT /api/custom-oauth-provider/:id":        accessTokenScopeRule("option:write"),
	"DELETE /api/custom-oauth-provider/:id":     accessTokenScopeRule("option:write"),
	"GET /api/ratio_sync/channels":              accessTokenScopeRule("option:read"),
	"POST /api/ratio_sync/fetch":                accessTokenScopeRule("option:write"),

	// router/api-router.go: /api/performance, /api/system-task, /api/system-info
	"GET /api/performance/stats":                   accessTokenScopeRule("ops:read"),
	"DELETE /api/performance/disk_cache":           accessTokenScopeRule("ops:write"),
	"POST /api/performance/reset_stats":            accessTokenScopeRule("ops:write"),
	"POST /api/performance/gc":                     accessTokenScopeRule("ops:write"),
	"GET /api/performance/logs":                    accessTokenScopeRule("ops:read"),
	"DELETE /api/performance/logs":                 accessTokenScopeRule("ops:write"),
	"POST /api/system-task/log-cleanup":            accessTokenScopeRule("ops:write"),
	"POST /api/system-task/log-cleanup/receipt-v1": accessTokenScopeRule("ops:write"),
	"GET /api/system-task/list":                    accessTokenScopeRule("ops:read"),
	"DELETE /api/system-task/history":              accessTokenScopeRule("ops:write"),
	"GET /api/system-task/current":                 accessTokenScopeRule("ops:read"),
	"GET /api/system-task/:task_id":                accessTokenScopeRule("ops:read"),
	"GET /api/system-info/instances":               accessTokenScopeRule("ops:read"),
	"GET /api/system-info/sync":                    accessTokenScopeRule("ops:read"),
	"DELETE /api/system-info/stale-instances":      accessTokenScopeRule("ops:write"),
	"DELETE /api/system-info/instances/:node_name": accessTokenScopeRule("ops:write"),

	// router/api-router.go: /api/plugin/task
	"GET /api/plugin/task":                           accessTokenScopeRule("plugin:read"),
	"POST /api/plugin/task":                          accessTokenScopeRule("plugin:write"),
	"PUT /api/plugin/task":                           accessTokenScopeRule("plugin:write"),
	"GET /api/plugin/task/runtime/status":            accessTokenScopeRule("plugin:read"),
	"GET /api/plugin/task/marketplace/sources":       accessTokenScopeRule("plugin:read"),
	"PUT /api/plugin/task/marketplace/sources":       accessTokenScopeRule("plugin:write"),
	"GET /api/plugin/task/:key":                      accessTokenScopeRule("plugin:read"),
	"GET /api/plugin/task/:key/icon":                 accessTokenScopeRule("plugin:read"),
	"GET /api/plugin/task/:key/versions":             accessTokenScopeRule("plugin:read"),
	"POST /api/plugin/task/:key/activate":            accessTokenScopeRule("plugin:write"),
	"POST /api/plugin/task/:key/status":              accessTokenScopeRule("plugin:write"),
	"POST /api/plugin/task/:key/dryrun":              accessTokenScopeRule("plugin:write"),
	"DELETE /api/plugin/task/:key/versions/:version": accessTokenScopeRule("plugin:write"),
	// router/api-router.go: /api/request_plugin
	"PUT /api/request_plugin/instances": accessTokenScopeRule("plugin:write"),
	"POST /api/request_plugin/dry_run":  accessTokenScopeRule("plugin:write"),

	// router/channel-router.go: the key route is RootAuth, not Casbin-guarded.
	"POST /api/channel/:id/key": accessTokenScopeRule(service.AccessTokenScopeOf(authz.ChannelSecretView)),

	// router/authz-router.go
	"GET /api/authz/catalog": accessTokenScopeRule("user:read"),

	// router/api-router.go: /api/token
	"GET /api/token/":             accessTokenScopeRule("api_key:read"),
	"GET /api/token/search":       accessTokenScopeRule("api_key:read"),
	"POST /api/token/search":      accessTokenScopeRule("api_key:read"),
	"GET /api/token/auto-groups":  accessTokenScopeRule("api_key:read"),
	"GET /api/token/group-status": accessTokenScopeRule("api_key:read"),
	"GET /api/token/group-health": accessTokenScopeRule("api_key:read"),
	"GET /api/token/:id":          accessTokenScopeRule("api_key:read"),
	"GET /api/token/:id/models":   accessTokenScopeRule("api_key:read"),
	"POST /api/token/:id/key":     accessTokenScopeRule("api_key:reveal"),
	"POST /api/token/":            accessTokenScopeRule("api_key:write"),
	"PUT /api/token/":             accessTokenScopeRule("api_key:write"),
	"DELETE /api/token/:id":       accessTokenScopeRule("api_key:write"),
	"POST /api/token/batch":       accessTokenScopeRule("api_key:write"),
	"POST /api/token/batch/keys":  accessTokenScopeRule("api_key:reveal"),

	// router/api-router.go: /api/redemption
	"GET /api/redemption/":           accessTokenScopeRule("redemption:read"),
	"GET /api/redemption/search":     accessTokenScopeRule("redemption:read"),
	"GET /api/redemption/:id":        accessTokenScopeRule("redemption:read"),
	"POST /api/redemption/":          accessTokenScopeRule("redemption:write"),
	"POST /api/redemption/batch":     accessTokenScopeRule("redemption:write"),
	"PUT /api/redemption/":           accessTokenScopeRule("redemption:write"),
	"DELETE /api/redemption/invalid": accessTokenScopeRule("redemption:write"),
	"DELETE /api/redemption/:id":     accessTokenScopeRule("redemption:write"),

	// router/api-router.go: /api/audit, /api/log, /api/data
	"GET /api/audit/self":                       accessTokenScopeRule("usage:read"),
	"GET /api/log/":                             accessTokenScopeRule("log:read"),
	"GET /api/log/stat":                         accessTokenScopeRule("log:read"),
	"GET /api/log/self/stat":                    accessTokenScopeRule("usage:read"),
	"GET /api/log/channel_affinity_usage_cache": accessTokenScopeRule("log:read"),
	"GET /api/log/search":                       accessTokenScopeRule("log:read"),
	"GET /api/log/self":                         accessTokenScopeRule("usage:read"),
	"GET /api/log/self/search":                  accessTokenScopeRule("usage:read"),
	"GET /api/log/export":                       accessTokenScopeRule("log:read"),
	"GET /api/log/self/export":                  accessTokenScopeRule("usage:read"),
	"GET /api/data/":                            accessTokenScopeRule("log:read"),
	"GET /api/data/admin-overview":              accessTokenScopeRule("log:read"),
	"GET /api/data/perf-metrics/summary":        accessTokenScopeRule("log:read"),
	"GET /api/data/users":                       accessTokenScopeRule("log:read"),
	"GET /api/data/self":                        accessTokenScopeRule("usage:read"),
	"GET /api/data/flow":                        accessTokenScopeRule("log:read"),
	"GET /api/data/flow/self":                   accessTokenScopeRule("usage:read"),

	// router/api-router.go: /api/group, /api/prefill_group
	"GET /api/group/":               accessTokenScopeRule("group:read"),
	"GET /api/prefill_group/":       accessTokenScopeRule("group:read"),
	"POST /api/prefill_group/":      accessTokenScopeRule("group:write"),
	"PUT /api/prefill_group/":       accessTokenScopeRule("group:write"),
	"DELETE /api/prefill_group/:id": accessTokenScopeRule("group:write"),

	// router/api-router.go: /api/mj, /api/task
	"GET /api/mj/self":                 accessTokenScopeRule("usage:read"),
	"GET /api/mj/":                     accessTokenScopeRule("log:read"),
	"GET /api/task/self":               accessTokenScopeRule("usage:read"),
	"GET /api/task":                    accessTokenScopeRule("log:read"),
	"GET /api/task/:task_id/artifacts": accessTokenScopeRule("usage:read"),

	// router/api-router.go: /api/vendors, /api/models (admin)
	"POST /api/vendors/operations/preview":  accessTokenScopeRule("model:read"),
	"POST /api/vendors/operations":          accessTokenScopeRule("model:write"),
	"GET /api/vendors/":                     accessTokenScopeRule("model:read"),
	"GET /api/vendors/search":               accessTokenScopeRule("model:read"),
	"GET /api/vendors/:id":                  accessTokenScopeRule("model:read"),
	"POST /api/vendors/":                    accessTokenScopeRule("model:write"),
	"PUT /api/vendors/":                     accessTokenScopeRule("model:write"),
	"DELETE /api/vendors/:id":               accessTokenScopeRule("model:write"),
	"GET /api/models/sync_upstream/preview": accessTokenScopeRule("model:read"),
	"POST /api/models/sync_upstream":        accessTokenScopeRule("model:write"),
	"POST /api/models/delete":               accessTokenScopeRule("model:write"),
	"GET /api/models/missing":               accessTokenScopeRule("model:read"),
	"GET /api/models/square_usage":          accessTokenScopeRule("log:read"),
	"GET /api/models/":                      accessTokenScopeRule("model:read"),
	"GET /api/models/search":                accessTokenScopeRule("model:read"),
	"GET /api/models/:id":                   accessTokenScopeRule("model:read"),
	"POST /api/models/":                     accessTokenScopeRule("model:write"),
	"PUT /api/models/":                      accessTokenScopeRule("model:write"),
	"DELETE /api/models/:id":                accessTokenScopeRule("model:write"),

	// router/api-router.go: /api/deployments
	"GET /api/deployments/settings":                     accessTokenScopeRule("deployment:read"),
	"POST /api/deployments/settings/test-connection":    accessTokenScopeRule("deployment:write"),
	"GET /api/deployments/":                             accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/search":                       accessTokenScopeRule("deployment:read"),
	"POST /api/deployments/test-connection":             accessTokenScopeRule("deployment:write"),
	"GET /api/deployments/hardware-types":               accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/locations":                    accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/available-replicas":           accessTokenScopeRule("deployment:read"),
	"POST /api/deployments/price-estimation":            accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/check-name":                   accessTokenScopeRule("deployment:read"),
	"POST /api/deployments/":                            accessTokenScopeRule("deployment:write"),
	"GET /api/deployments/:id":                          accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/:id/logs":                     accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/:id/containers":               accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/:id/containers/:container_id": accessTokenScopeRule("deployment:read"),
	"PUT /api/deployments/:id":                          accessTokenScopeRule("deployment:write"),
	"PUT /api/deployments/:id/name":                     accessTokenScopeRule("deployment:write"),
	"POST /api/deployments/:id/extend":                  accessTokenScopeRule("deployment:write"),
	"DELETE /api/deployments/:id":                       accessTokenScopeRule("deployment:write"),

	// router/relay-router.go
	"POST /pg/chat/completions": accessTokenSessionRule,
}

var (
	permissionRouteRulesMu sync.RWMutex
	permissionRouteRules   = map[string]accessTokenRouteRule{}
)

// DeclareAccessTokenPermissionRoute records that the Casbin permission guarding
// a route is also the token scope it requires. It runs while routes are
// registered and panics on conflicting declarations.
func DeclareAccessTokenPermissionRoute(method, fullPath string, permission authz.Permission) {
	key := method + " " + fullPath
	rule := accessTokenScopeRule(service.AccessTokenScopeOf(permission))
	if _, ok := accessTokenRouteRules[key]; ok {
		panic(fmt.Sprintf("access token route %s is declared twice", key))
	}
	permissionRouteRulesMu.Lock()
	defer permissionRouteRulesMu.Unlock()
	if existing, ok := permissionRouteRules[key]; ok && existing != rule {
		panic(fmt.Sprintf("access token route %s is declared with %s and %s", key, existing.scope, rule.scope))
	}
	permissionRouteRules[key] = rule
}

// AccessTokenRouteRule returns the rule for "METHOD /full/path".
func AccessTokenRouteRule(key string) (accessTokenRouteRule, bool) {
	if rule, ok := accessTokenRouteRules[key]; ok {
		return rule, true
	}
	permissionRouteRulesMu.RLock()
	defer permissionRouteRulesMu.RUnlock()
	rule, ok := permissionRouteRules[key]
	return rule, ok
}

// AccessTokenRouteRuleKeys lists every declared route key, sorted.
func AccessTokenRouteRuleKeys() []string {
	permissionRouteRulesMu.RLock()
	keys := slices.Collect(maps.Keys(permissionRouteRules))
	permissionRouteRulesMu.RUnlock()
	keys = slices.AppendSeq(keys, maps.Keys(accessTokenRouteRules))
	slices.Sort(keys)
	return keys
}

// Scope returns the token scope the rule requires, or "" for any/session rules.
func (rule accessTokenRouteRule) Scope() string {
	return rule.scope
}

// Kind names the rule category: "scope", "any" or "session".
func (rule accessTokenRouteRule) Kind() string {
	switch rule.kind {
	case accessTokenRuleScope:
		return "scope"
	case accessTokenRuleAny:
		return "any"
	case accessTokenRuleSession:
		return "session"
	}
	return ""
}
