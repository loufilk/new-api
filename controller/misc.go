package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/pkg/lifecycle"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/console_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/semaphore"
)

func TestStatus(c *gin.Context) {
	err := model.PingDB()
	if err != nil {
		writeAccountStatusError(c, http.StatusServiceUnavailable, "Database connection failed")
		return
	}
	// 获取HTTP统计信息
	httpStats := middleware.GetStats()
	c.JSON(http.StatusOK, gin.H{
		"success":    true,
		"message":    "Server is running",
		"http_stats": httpStats,
	})
	return
}

func GetStatus(c *gin.Context) {
	// This public capability flag is non-secret and fails closed. Do not allow
	// a browser/proxy cache or another node's OptionMap to grant pool access.
	c.Header("Cache-Control", "no-store")
	body, err := publicStatusBody(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": http.StatusText(http.StatusInternalServerError)})
		return
	}
	// Never hold the settings lock across a potentially slow client write.
	c.Data(http.StatusOK, "application/json; charset=utf-8", body)
}

type statusNotices struct {
	source string
	public common.RawMessage
}

var lastStatusNotices atomic.Pointer[statusNotices]

// Called under OptionMapRWMutex. Only the public projection can be embedded
// in the response. Keep one immutable entry, invalidated by any edit.
func publicStatusNotices() (common.RawMessage, error) {
	source := console_setting.GetConsoleSetting().Announcements
	if cached := lastStatusNotices.Load(); cached != nil && cached.source == source {
		return cached.public, nil
	}
	data, err := common.Marshal(console_setting.GetAnnouncements())
	if err != nil {
		return nil, err
	}
	lastStatusNotices.Store(&statusNotices{source: source, public: data})
	return data, nil
}

func publicStatusBody(ctx context.Context) ([]byte, error) {
	accountPoolEnabled, _ := model.AccountPoolEnabled(ctx)
	invoicePolicy := model.GetCustomerInvoicePolicy()
	invoiceCenterVisible := false
	if invoicePolicy.CenterVisible {
		invoiceSettings, err := model.GetCustomerInvoiceSettings(ctx)
		invoiceCenterVisible = err == nil && invoiceSettings.CenterEnabled
	}

	cs := console_setting.GetConsoleSetting()
	passkeySetting := system_setting.PasskeySettingsSnapshot()
	googleAvailable := oauth.GoogleConfigurationError() == nil
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()

	legalSetting := system_setting.GetLegalSettings()

	data := gin.H{
		"account_pool_enabled":            accountPoolEnabled,
		"customer_invoice_enabled":        invoicePolicy.Enabled && invoiceCenterVisible,
		"customer_invoice_center_visible": invoiceCenterVisible,
		"model_test_enabled":              false,
		"model_test_settings_available":   false,
		"version":                         common.Version,
		"start_time":                      common.StartTime,
		"email_verification":              common.EmailVerificationEnabled,
		"github_oauth":                    common.GitHubOAuthEnabled,
		"github_client_id":                common.GitHubClientId,
		"discord_oauth":                   system_setting.GetDiscordSettings().Enabled,
		"discord_client_id":               system_setting.GetDiscordSettings().ClientId,
		"linuxdo_oauth":                   common.LinuxDOOAuthEnabled,
		"linuxdo_client_id":               common.LinuxDOClientId,
		"linuxdo_minimum_trust_level":     common.LinuxDOMinimumTrustLevel,
		"telegram_oauth":                  common.TelegramOAuthEnabled,
		"google_oauth":                    googleAvailable,
		"google_oauth_configured":         googleAvailable,
		"telegram_oauth_configured":       oauth.TelegramConfigurationError() == nil,
		"telegram_bot_name":               common.TelegramBotName,
		"theme":                           "default",
		"system_name":                     common.SystemName,
		"logo":                            common.Logo,
		"footer_html":                     common.Footer,
		"wechat_qrcode":                   common.WeChatAccountQRCodeImageURL,
		"wechat_login":                    common.WeChatAuthEnabled,
		"server_address":                  system_setting.ServerAddress,
		"turnstile_check":                 common.TurnstileCheckEnabled,
		"turnstile_site_key":              common.TurnstileSiteKey,
		"docs_link":                       operation_setting.GetGeneralSetting().DocsLink,
		"quota_per_unit":                  common.QuotaPerUnit,
		"max_token_groups":                service.MaxTokenGroupRoutes(),
		// 兼容旧前端：保留 display_in_currency，同时提供新的 quota_display_type
		"display_in_currency":           operation_setting.IsCurrencyDisplay(),
		"quota_display_type":            operation_setting.GetQuotaDisplayType(),
		"custom_currency_symbol":        operation_setting.GetGeneralSetting().CustomCurrencySymbol,
		"custom_currency_exchange_rate": operation_setting.GetGeneralSetting().CustomCurrencyExchangeRate,
		"enable_batch_update":           common.BatchUpdateEnabled,
		"enable_drawing":                common.DrawingEnabled,
		"enable_task":                   common.TaskEnabled,
		"enable_data_export":            common.DataExportEnabled,
		"data_export_default_time":      common.DataExportDefaultTime,
		"default_collapse_sidebar":      common.DefaultCollapseSidebar,
		"mj_notify_enabled":             setting.MjNotifyEnabled,
		"chats":                         setting.Chats,
		"demo_site_enabled":             operation_setting.DemoSiteEnabled,
		"self_use_mode_enabled":         operation_setting.SelfUseModeEnabled,
		"register_enabled":              common.RegisterEnabled,
		"password_login_enabled":        common.PasswordLoginEnabled,
		"password_register_enabled":     common.PasswordRegisterEnabled,
		"default_use_auto_group":        setting.DefaultUseAutoGroup,

		"password_login_encryption_enabled": common.PasswordLoginEncryptionEnabled,

		"usd_exchange_rate": operation_setting.USDExchangeRate,
		"price":             operation_setting.Price,
		"stripe_unit_price": setting.StripeUnitPrice,

		// 面板启用开关
		"api_info_enabled":      cs.ApiInfoEnabled,
		"uptime_kuma_enabled":   cs.UptimeKumaEnabled,
		"announcements_enabled": cs.AnnouncementsEnabled,
		"faq_enabled":           cs.FAQEnabled,

		// 模块管理配置
		"HeaderNavModules":    common.OptionMap["HeaderNavModules"],
		"SidebarModulesAdmin": common.OptionMap["SidebarModulesAdmin"],

		"oidc_enabled":                system_setting.GetOIDCSettings().Enabled,
		"oidc_client_id":              system_setting.GetOIDCSettings().ClientId,
		"oidc_authorization_endpoint": system_setting.GetOIDCSettings().AuthorizationEndpoint,
		"oidc_display_name":           system_setting.GetOIDCSettings().GetEffectiveDisplayName(),
		"passkey_login":               passkeySetting.Enabled,
		"passkey_display_name":        passkeySetting.RPDisplayName,
		"passkey_rp_id":               passkeySetting.EffectiveRPID(),
		"passkey_rp_ids":              passkeySetting.RelyingPartyIDs(),
		"passkey_allow_insecure":      passkeySetting.AllowInsecureOrigin,
		"passkey_user_verification":   passkeySetting.UserVerification,
		"passkey_attachment":          passkeySetting.AttachmentPreference,
		"setup":                       constant.Setup,
		"user_agreement_enabled":      legalSetting.UserAgreement != "",
		"privacy_policy_enabled":      legalSetting.PrivacyPolicy != "",
		"checkin_enabled":             operation_setting.GetCheckinSetting().Enabled,
		"log_export_enabled":          operation_setting.GetLogSetting().UserExportEnabled,
		"log_max_range_days":          operation_setting.GetLogSetting().MaxRangeDays,
		"quota_remind_enabled":        common.QuotaRemindEnabled,
		"quota_remind_threshold":      common.QuotaRemindThreshold,
	}

	// 根据启用状态注入可选内容
	if cs.ApiInfoEnabled {
		data["api_info"] = console_setting.GetApiInfo()
	}
	if cs.AnnouncementsEnabled {
		notices, err := publicStatusNotices()
		if err != nil {
			return nil, err
		}
		data["announcements"] = notices
	}
	if cs.FAQEnabled {
		data["faq"] = console_setting.GetFAQ()
	}

	// Add enabled custom OAuth providers
	customProviders := oauth.GetEnabledCustomProviders()
	if len(customProviders) > 0 {
		type CustomOAuthInfo struct {
			Id                    int    `json:"id"`
			Name                  string `json:"name"`
			Slug                  string `json:"slug"`
			Icon                  string `json:"icon"`
			ClientId              string `json:"client_id"`
			AuthorizationEndpoint string `json:"authorization_endpoint"`
			Scopes                string `json:"scopes"`
		}
		providersInfo := make([]CustomOAuthInfo, 0, len(customProviders))
		for _, p := range customProviders {
			config := p.GetConfig()
			providersInfo = append(providersInfo, CustomOAuthInfo{
				Id:                    config.Id,
				Name:                  config.Name,
				Slug:                  config.Slug,
				Icon:                  config.Icon,
				ClientId:              config.ClientId,
				AuthorizationEndpoint: config.AuthorizationEndpoint,
				Scopes:                config.Scopes,
			})
		}
		data["custom_oauth_providers"] = providersInfo
	}

	return common.Marshal(gin.H{
		"success": true,
		"message": "",
		"data":    data,
	})
}

func GetNotice(c *gin.Context) {
	common.OptionMapRWMutex.RLock()
	notice := common.OptionMap["Notice"]
	common.OptionMapRWMutex.RUnlock()
	serveRevalidatedJSON(c, notice)
}

func GetAbout(c *gin.Context) {
	common.OptionMapRWMutex.RLock()
	about := common.OptionMap["About"]
	common.OptionMapRWMutex.RUnlock()
	serveRevalidatedJSON(c, about)
}

func GetUserAgreement(c *gin.Context) {
	serveRevalidatedJSON(c, system_setting.GetLegalSettings().UserAgreement)
}

func GetPrivacyPolicy(c *gin.Context) {
	serveRevalidatedJSON(c, system_setting.GetLegalSettings().PrivacyPolicy)
}

func GetMidjourney(c *gin.Context) {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    common.OptionMap["Midjourney"],
	})
	return
}

func GetHomePageContent(c *gin.Context) {
	common.OptionMapRWMutex.RLock()
	homePageContent := common.OptionMap["HomePageContent"]
	common.OptionMapRWMutex.RUnlock()
	serveRevalidatedJSON(c, homePageContent)
}

// Keep account lookups and mail transport off the public response path.
// Admission is bounded independently of whether the mailbox exists.
const accountEmailCapacity = 8

var accountEmailSlots = semaphore.NewWeighted(accountEmailCapacity)
var accountEmailWorkers atomic.Pointer[lifecycle.Group]

func dispatchAccountEmail(c *gin.Context, email string, deliver func(context.Context, string)) {
	if !submitAccountEmail(email, deliver) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "Please try again later."})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
}

// Group admission is atomic with BeginDrain. Use the work context, not the
// request or scheduling context: an accepted delivery survives normal drain.
func submitAccountEmail(email string, deliver func(context.Context, string)) bool {
	group := accountEmailWorkers.Load()
	if group == nil || !accountEmailSlots.TryAcquire(1) {
		return false
	}
	accepted := group.Go("account-email", func(_, work context.Context) {
		defer accountEmailSlots.Release(1)
		ctx, cancel := context.WithTimeout(work, 45*time.Second)
		defer cancel()
		defer func() {
			if recover() != nil {
				logger.LogWarn(ctx, "account email delivery unavailable")
			}
		}()
		if ctx.Err() != nil {
			logger.LogWarn(ctx, "account email delivery unavailable")
			return
		}
		deliver(ctx, email)
	})
	if !accepted {
		accountEmailSlots.Release(1)
	}
	return accepted
}

// Revoke synchronously inside the admitted worker, including after a
// transport timeout. Never detach a database operation from the shutdown join.
func cleanupAccountEmail(ctx context.Context, revoke func(context.Context) error) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := revoke(cleanup); err != nil && !errors.Is(err, model.ErrAuthFlowConsumed) && !errors.Is(err, model.ErrAuthFlowExpired) {
		logger.LogWarn(cleanup, "account email delivery cleanup unavailable")
	}
}

func registrationEmailAllowed() bool {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return common.RegisterEnabled && common.PasswordRegisterEnabled && common.EmailVerificationEnabled
}

func passwordRecoveryAllowed() bool {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return common.PasswordLoginEnabled
}

func SendEmailVerification(c *gin.Context) {
	setAuthNoStore(c)
	if !registrationEmailAllowed() {
		common.ApiErrorT(c, "Email verification for registration is disabled")
		return
	}
	email, err := service.ValidateAccountEmail(c.Query("email"))
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}

	dispatchAccountEmail(c, email, deliverRegistrationEmail)
}

func deliverRegistrationEmail(ctx context.Context, email string) {
	if !registrationEmailAllowed() {
		return
	}
	code := common.GenerateVerificationCode(8)
	err := model.CreateRegistrationEmailCode(ctx, email, code, time.Duration(common.VerificationValidMinutes)*time.Minute)
	if errors.Is(err, model.ErrEmailAlreadyTaken) {
		return
	}
	if err != nil {
		logger.LogWarn(ctx, "registration email issuance unavailable")
		return
	}
	revoke := func(cleanup context.Context) error {
		return model.RevokeRegistrationEmailCodeContext(cleanup, email, code)
	}
	if !registrationEmailAllowed() {
		cleanupAccountEmail(ctx, revoke)
		return
	}
	subject := fmt.Sprintf("【%s】邮箱验证码", common.SystemName)
	publicHost := system_setting.PublicSiteDisplayHost()
	plainText, content := renderAuthEmail(authEmailContent{
		Heading:         "邮箱验证",
		Intro:           fmt.Sprintf("您正在进行%s邮箱验证。", common.SystemName),
		Code:            code,
		ValidityLabel:   "验证码",
		ValidityMinutes: common.VerificationValidMinutes,
		SystemName:      common.SystemName,
		PublicHost:      publicHost,
	})
	err = common.SendEmailWithPlainTextContext(ctx, subject, email, plainText, content)
	if err != nil {
		cleanupAccountEmail(ctx, revoke)
		logger.LogWarn(ctx, "registration email delivery unavailable")
	}
}

func passwordRecoveryURL(address, email, token string) (string, error) {
	base, err := url.Parse(strings.TrimSpace(address))
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") || base.User != nil {
		return "", model.ErrAuthFlowInvalid
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/user/reset"
	base.RawPath, base.Fragment = "", ""
	base.RawQuery = url.Values{"email": {email}, "token": {token}}.Encode()
	return base.String(), nil
}

func SendPasswordResetEmail(c *gin.Context) {
	setAuthNoStore(c)
	if !passwordRecoveryAllowed() {
		common.ApiErrorT(c, "Password login has been disabled by administrator")
		return
	}
	email := model.NormalizeEmail(c.Query("email"))
	if err := common.Validate.Var(email, "required,email"); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	dispatchAccountEmail(c, email, deliverPasswordRecovery)
}

func deliverPasswordRecovery(ctx context.Context, email string) {
	if !passwordRecoveryAllowed() {
		return
	}
	delivery, err := model.IssuePasswordRecovery(ctx, email, time.Duration(common.VerificationValidMinutes)*time.Minute)
	if err == nil {
		link, err := passwordRecoveryURL(system_setting.ServerAddress, model.NormalizeEmail(delivery.Email), delivery.Token)
		if err == nil && !passwordRecoveryAllowed() {
			err = model.ErrAuthFlowInvalid
		}
		if err == nil {
			subject := fmt.Sprintf("【%s】密码重置", common.SystemName)
			plainText, content := renderAuthEmail(authEmailContent{
				Heading:         "密码重置",
				Intro:           fmt.Sprintf("您正在进行%s密码重置。", common.SystemName),
				Link:            link,
				ActionLabel:     "重置密码",
				ValidityLabel:   "重置链接",
				ValidityMinutes: common.VerificationValidMinutes,
				SystemName:      common.SystemName,
				PublicHost:      system_setting.PublicSiteDisplayHost(),
			})
			err = common.SendEmailWithPlainTextContext(ctx, subject, delivery.Email, plainText, content)
		}
		if err != nil {
			// Only revoke this delivery's proof; a concurrent newer request keeps
			// its own link. The same atomic flow operation prevents replay.
			cleanupAccountEmail(ctx, func(cleanup context.Context) error {
				return model.RevokePasswordRecoveryDelivery(cleanup, delivery.Token)
			})
			logger.LogWarn(ctx, "password recovery email delivery unavailable")
		}
	} else if !errors.Is(err, model.ErrAuthFlowInvalid) {
		logger.LogWarn(ctx, "password recovery issuance unavailable")
	}

}

type PasswordResetRequest struct {
	Email string `json:"email"`
	Token string `json:"token"`
}

func ResetPassword(c *gin.Context) {
	setAuthNoStore(c)
	if !passwordRecoveryAllowed() {
		common.ApiErrorT(c, "Password login has been disabled by administrator")
		return
	}
	var req PasswordResetRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	req.Email = model.NormalizeEmail(req.Email)
	if req.Email == "" || req.Token == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	password, err := common.GenerateRandomCharsKey(24)
	if err != nil {
		writeAuthSessionError(c, err)
		return
	}
	userID, err := model.FinishPasswordRecovery(req.Email, req.Token, password)
	if err != nil {
		if errors.Is(err, model.ErrAuthFlowInvalid) || errors.Is(err, model.ErrAuthFlowExpired) || errors.Is(err, model.ErrAuthFlowConsumed) {
			common.ApiErrorT(c, "Password reset link is invalid or has expired")
			return
		}
		// Do not log database error text from authentication writes.
		logger.LogError(c.Request.Context(), "password recovery update unavailable")
		writeAuthSessionError(c, errors.New("password recovery unavailable"))
		return
	}
	if err := model.PublishUserAuthCache(userID); err != nil {
		logger.LogWarn(c.Request.Context(), "password recovery cache refresh unavailable")
	}
	// The committed auth epoch already rejects old credentials. Do not report
	// a failed password reset after the new password has been committed.
	if _, err := model.RevokeAllUserSessions(userID, "password_reset"); err != nil {
		logger.LogWarn(c.Request.Context(), "password recovery session cleanup unavailable")
	}
	recordUserSecurityAudit(c, userID, "user.password_reset", map[string]any{"success": true})
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": password})
}
