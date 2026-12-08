//go:build speed_canvas_qa

// This command creates synthetic UI records only in the supervisor's disposable
// loopback database. It is not included in the gateway executable.
package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const (
	fixtureDSN = "postgres://qa@127.0.0.1:56561/speed_canvas_ui?sslmode=disable"
	mockURL    = "http://127.0.0.1:56564"
	rootID     = 88101
	memberID   = 88102
	agentID    = 88103
	channelID  = 88201
	poolID     = 88202
	quotaUnit  = 500000
)

func require(step string, err error) {
	if err != nil {
		// A database error can contain credential-bearing SQL parameters.
		fmt.Fprintln(os.Stderr, "Synthetic fixture failed at "+step+"; no credential details logged")
		os.Exit(1)
	}
}

func randomBytes(n int) []byte {
	value := make([]byte, n)
	_, err := rand.Read(value)
	require("random source", err)
	return value
}

func create(db *gorm.DB, label string, value any) {
	require(label, db.Create(value).Error)
}

func main() {
	if len(os.Args) != 2 || os.Getenv("SPEED_CANVAS_QA_OWNED") != "1" || os.Getenv("SQL_DSN") != fixtureDSN {
		panic("requires the owned speed_canvas_ui loopback fixture and one manifest path")
	}
	password := os.Getenv("QA_SEED_PASSWORD")
	if len(password) < 24 || len(os.Getenv("SESSION_SECRET")) < 32 {
		panic("requires generated local password and session secret")
	}
	if _, err := os.Stat(os.Args[1]); !os.IsNotExist(err) {
		panic("refusing to replace an existing fixture manifest")
	}
	mainURL := strings.TrimRight(os.Getenv("QA_PUBLIC_URL"), "/")
	if mainURL == "" {
		mainURL = "http://localhost:3000"
	}
	canvasURL := strings.TrimRight(os.Getenv("QA_CANVAS_PUBLIC_URL"), "/")
	if canvasURL == "" {
		canvasURL = "http://localhost:4301"
	}
	for _, raw := range []string{mainURL, canvasURL} {
		parsed, parseErr := url.Parse(raw)
		if parseErr != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "" ||
			(parsed.Scheme != "https" && (parsed.Scheme != "http" || parsed.Hostname() != "localhost" && parsed.Hostname() != "127.0.0.1")) {
			panic("QA public URLs must be HTTPS origins or HTTP loopback origins")
		}
	}
	common.SessionSecret = os.Getenv("SESSION_SECRET")
	common.CryptoSecret = common.SessionSecret
	common.RedisEnabled = false
	common.SetLogDatabaseType(common.DatabaseTypePostgreSQL)
	db, err := model.OpenPrimaryForMaintenance(false)
	require("open local database", err)
	db = db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
	model.DB, model.LOG_DB = db, db
	sqlDB, err := db.DB()
	require("database handle", err)
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(4)
	var version string
	require("version", db.Raw("SHOW server_version_num").Scan(&version).Error)
	if version != "180006" {
		panic("PostgreSQL 18.6 is required")
	}
	var existing int64
	require("empty database ownership", db.Model(&model.User{}).Count(&existing).Error)
	if existing != 0 {
		panic("refusing to seed a database containing users")
	}
	now := time.Now().Unix()
	falseValue, trueValue := false, true
	users := make(map[string]map[string]any)
	keys := make(map[string]map[string]any)
	userRows := make(map[string]model.User)
	for i, name := range []string{"root", "member", "agent", "mfa", "reset", "reset_alias"} {
		hash, err := common.HashAccountPassword(password)
		require("hash synthetic password", err)
		role := common.RoleCommonUser
		if name == "root" {
			role = common.RoleRootUser
		}
		username, email := "canvasqa_"+name, name+"@example.test"
		u := model.User{Id: rootID + i, Username: username, Password: hash, DisplayName: "QA " + name,
			Role: role, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, CacheRevision: 1,
			Email: email, EmailVerifiedAddress: model.NormalizeEmail(email), EmailVerifiedAt: now,
			EmailVerificationVersion: 1, AffCode: "cq" + name, Quota: 1000 * quotaUnit,
			QuotaPaid: 1000 * quotaUnit, CreatedAt: now - 7*86400}
		u.SetSetting(dto.UserSetting{Language: "zh", BillingPreference: "wallet_only", RecordIpLog: true,
			QuotaWarningEnabled: &falseValue, ChannelNotifyEnabled: &falseValue})
		create(db, "user "+name, &u)
		userRows[name] = u
		users[name] = map[string]any{"id": u.Id, "username": username, "password": password, "email": email, "role": role}
		if i < 3 {
			tok := model.Token{Id: 88301 + i, UserId: u.Id, Key: hex.EncodeToString(randomBytes(32)),
				Name: "QA " + name, Status: common.TokenStatusEnabled, CreatedTime: now - 86400,
				ExpiredTime: -1, RemainQuota: 1000 * quotaUnit, Group: "default", SmartRouting: true,
				RoutingStrategy: "speed", AllowUserQuotaQuery: true, CacheRevision: 1}
			create(db, "API key "+name, &tok)
			keys[name] = map[string]any{"user_id": u.Id, "token_id": tok.Id, "key": "sk-" + tok.Key}
		}
	}
	create(db, "setup marker", &model.Setup{Version: "speed-canvas-ui-qa", InitializedAt: now})
	options := map[string]string{
		"ServerAddress": mainURL, "PasswordLoginEnabled": "true", "PasswordRegisterEnabled": "true",
		"RegisterEnabled": "true", "EmailVerificationEnabled": "false", "TurnstileCheckEnabled": "false",
		"GroupRatio": `{"default":1}`, "GroupGroupRatio": `{}`, "ModelPrice": `{}`,
		"ModelRatio":                   `{"gpt-qa-chat":0.5,"gpt-4o-mini":0.075,"gpt-image-1":1}`,
		"CompletionRatio":              `{"gpt-qa-chat":2,"gpt-4o-mini":4,"gpt-image-1":1}`,
		"billing_setting.billing_mode": `{"gpt-qa-chat":"tiered_expr","gpt-4o-mini":"ratio","gpt-image-1":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"gpt-qa-chat":"tier(\"qa\", p*1 + c*2)","gpt-image-1":"tier(\"qa\", fixed(0.01)) * image_count"}`,
		"AccountPoolEnabled":           "true", "DataExportEnabled": "true", "ModelTestEnabled": "true",
		"PayAddress": mockURL, "EpayId": "qa-local-merchant", "EpayKey": hex.EncodeToString(randomBytes(32)),
		"PayMethods":                           `[{"type":"alipay","name":"支付宝","icon":"SiAlipay"}]`,
		"payment_setting.compliance_confirmed": "true", "payment_setting.compliance_terms_version": "v1",
	}
	for key, value := range options {
		row := model.Option{Key: key, Value: value}
		require("option "+key, db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}},
			DoUpdates: clause.AssignmentColumns([]string{"value"})}).Create(&row).Error)
	}
	require("option cache", model.InitOptionMapStrict())
	base := mockURL
	create(db, "mock channel", &model.Channel{Id: channelID, Type: 1, Key: "synthetic-upstream-key",
		Name: "QA 本地模型", Status: common.ChannelStatusEnabled, BaseURL: &base,
		Models: "gpt-qa-chat,gpt-4o-mini,gpt-image-1", Group: "default", CreatedTime: now})
	create(db, "account pool channel", &model.Channel{Id: poolID, Type: constant.ChannelTypeSub2API,
		Key: "synthetic-pool-relay-key", Name: "QA 账户池", Status: common.ChannelStatusEnabled,
		BaseURL: &base, Models: "", Group: "default", CreatedTime: now})
	vendor := model.Vendor{Name: "QA 本地供应商", Description: "隔离验收使用的合成模型", Icon: "OpenAI", Status: 1, CreatedTime: now, UpdatedTime: now}
	create(db, "vendor", &vendor)
	modelIDs := make(map[string]int)
	contextLength, outputTokens := 200000, 131072
	for _, name := range []string{"gpt-qa-chat", "gpt-4o-mini", "gpt-image-1"} {
		create(db, "model ability", &model.Ability{Group: "default", Model: name, ChannelId: channelID, Enabled: true})
		output, endpoints := `["text"]`, `["openai"]`
		if name == "gpt-image-1" {
			output, endpoints = `["image"]`, `["image-generation"]`
		}
		row := model.Model{ModelName: name, VendorID: vendor.Id, Description: "本地模拟上游，供页面与钱包联调验收",
			Icon: "OpenAI", Tags: "QA", Endpoints: endpoints, Status: 1, SyncOfficial: 0,
			ContextLength: &contextLength, MaxOutputTokens: &outputTokens, InputModalities: `["text"]`,
			OutputModalities: output, Capabilities: `[]`, BonusEligible: &trueValue, CreatedTime: now, UpdatedTime: now}
		create(db, "model metadata", &row)
		require("local metadata source", db.Model(&row).Update("sync_official", 0).Error)
		modelIDs[name] = row.Id
	}
	for _, name := range []string{"root", "member", "agent"} {
		u := userRows[name]
		for day := range 3 {
			created := now - int64(day)*86400 - 60
			requestID := fmt.Sprintf("qa-ui-%s-%d", name, day)
			create(db, "usage log", &model.Log{UserId: u.Id, Username: u.Username, CreatedAt: created,
				Type: model.LogTypeConsume, Content: "Synthetic local UI record", TokenName: "QA " + name,
				TokenId: keys[name]["token_id"].(int), ModelName: "gpt-qa-chat", Quota: 80,
				PromptTokens: 128, CompletionTokens: 16, UseTime: 1, IsStream: day%2 == 0, ChannelId: channelID,
				Group: "default", Ip: "127.0.0.1", RequestId: requestID, Other: `{"synthetic_fixture":true,"billing_mode":"speed_first"}`})
			create(db, "dashboard usage", &model.QuotaData{UserID: u.Id, Username: u.Username,
				ModelName: "gpt-qa-chat", CreatedAt: created / 3600 * 3600, UseGroup: "default",
				TokenID: keys[name]["token_id"].(int), ChannelID: channelID, NodeName: "qa-local",
				TokenUsed: 144, Count: 1, Quota: 80})
		}
		create(db, "audit history", &model.AuditLog{UserId: u.Id, Username: u.Username, ActorRole: u.Role,
			EventId: "qa-audit-" + name, CreatedAt: now - 30, Category: "operation", Action: "qa_fixture",
			AuthMethod: "password", Ip: "127.0.0.1", UserAgent: "Synthetic local QA", Method: "GET",
			Route: "/api/user/self", Status: 200, Success: true, RequestId: "qa-audit-request-" + name,
			Content: "Synthetic local UI record"})
	}
	task := model.Task{TaskID: "qa-completed-image", Platform: constant.TaskPlatform("sora"), UserId: memberID,
		ChannelId: channelID, Group: "default", Quota: 5000, Action: "image", Status: model.TaskStatusSuccess,
		CreatedAt: now - 300, UpdatedAt: now - 298, SubmitTime: now - 300, StartTime: now - 299,
		FinishTime: now - 298, Progress: "100%", Properties: model.Properties{Input: "合成验收图片", OriginModelName: "gpt-image-1"}}
	task.SetData(map[string]any{"url": mainURL + "/__qa/provider/fixture.png", "synthetic_fixture": true})
	create(db, "completed task", &task)
	drawing := model.Midjourney{UserId: memberID, Action: "IMAGINE", MjId: "qa-drawing-completed", Code: 1,
		Prompt: "合成验收图片", Description: "本地验收图片", ImageUrl: mainURL + "/__qa/provider/fixture.png",
		Status: "SUCCESS", Progress: "100%", SubmitTime: (now - 400) * 1000, StartTime: (now - 399) * 1000,
		FinishTime: (now - 398) * 1000, ChannelId: channelID, Quota: 5000, Buttons: `[]`, Properties: `{}`, BillingAccounted: true}
	create(db, "completed drawing", &drawing)
	ticket := model.SupportTicket{UserID: memberID, Subject: "QA：查看图片计费明细", Category: "billing",
		ContactEmail: userRows["member"].Email, Status: "awaiting_user", UserUnread: true,
		LastMessageAt: now - 10, CreatedAt: now - 120, UpdatedAt: now - 10}
	create(db, "support ticket", &ticket)
	create(db, "support question", &model.SupportTicketMessage{TicketID: ticket.ID, AuthorUserID: memberID,
		AuthorRole: "user", Content: "请协助核对这笔本地模拟调用的计费明细。", CreatedAt: now - 120})
	create(db, "support reply", &model.SupportTicketMessage{TicketID: ticket.ID, AuthorUserID: rootID,
		AuthorRole: "admin", Content: "已找到对应调用，请在用量日志中打开详情查看。", CreatedAt: now - 10})
	plan := model.SubscriptionPlan{Title: "QA 体验套餐", Subtitle: "本地验收使用", PriceAmount: 10, Currency: "USD",
		DurationUnit: model.SubscriptionDurationMonth, DurationValue: 1, Enabled: true,
		AllowBalancePay: &trueValue, AllowWalletOverflow: &trueValue, TotalAmount: 50 * quotaUnit,
		QuotaResetPeriod: model.SubscriptionResetNever}
	create(db, "subscription plan", &plan)
	create(db, "subscription instance", &model.UserSubscription{UserId: memberID, PlanId: plan.Id,
		AmountTotal: plan.TotalAmount, AmountUsed: quotaUnit, QuotaPeriod: 1, Status: "active", Source: "order",
		StartTime: now - 86400, EndTime: now + 29*86400, PrevUserGroup: "default", AllowWalletOverflow: true})
	create(db, "subscription order", &model.SubscriptionOrder{UserId: memberID, PlanId: plan.Id, Money: 10,
		TradeNo: "QA-SUBSCRIPTION-ORDER", PaymentMethod: "balance", PaymentProvider: "balance",
		Status: common.TopUpStatusSuccess, CreateTime: now - 86410, CompleteTime: now - 86400})
	partner := model.PartnerApplication{UserID: memberID, ActiveUserID: new(memberID), RequestKey: "qa-partner",
		RequestHash: strings.Repeat("a", 64), SiteName: "QA 合作站点", SiteURL: "https://example.test",
		ContactType: "email", Contact: userRows["member"].Email, Description: "本地页面审核验收数据",
		QuotesJSON: `[{"platform":"openai","group":"default","models":"gpt-qa-chat","rate":"1","description":"本地合成报价"}]`,
		Status:     model.PartnerApplicationSubmitted, Revision: 1, CreatedAt: now - 200, UpdatedAt: now - 200}
	create(db, "partner application", &partner)
	create(db, "partner application event", &model.PartnerApplicationEvent{ApplicationID: partner.ID,
		ActorID: memberID, UserID: memberID, Action: "submit", ToStatus: model.PartnerApplicationSubmitted,
		Note: "Synthetic local UI record", CreatedAt: now - 200})
	// These receipt facts exist only in the disposable QA database. No payment
	// provider is called; the normal invoice workflow reads their typed contract.
	invoiceIDs := make([]int64, 0, 2)
	topupIDs := make([]int, 0, 3)
	policy := model.CustomerInvoicePolicy{CenterVisible: true, Enabled: true, MerchantScope: "qa-local-merchant"}
	for index := range 3 {
		reference := fmt.Sprintf("QA-INVOICE-%d", index)
		receiptHash := sha256.Sum256([]byte("epay\x00" + reference))
		receipt := model.PaymentReceipt{ReceiptKey: hex.EncodeToString(receiptHash[:]), Provider: model.PaymentProviderEpay,
			ProviderReference: reference, LocalOrderKey: reference, MerchantScope: policy.MerchantScope,
			Environment: "live", Purpose: "topup", OwnerUserID: memberID, Currency: "CNY", CurrencyExponent: 2,
			PaidMinor: 10000, PaidAt: now - 3600, VerifiedAt: now - 3500, VerifiedBy: rootID}
		create(db, "synthetic invoice receipt", &receipt)
		topup := model.TopUp{UserId: memberID, TradeNo: reference, Amount: quotaUnit, Money: 100,
			PaymentProvider: model.PaymentProviderEpay, PaymentMethod: "alipay", PaymentReceiptID: receipt.ID,
			PaidProviderReference: reference, PaidMerchantScope: policy.MerchantScope, PaidEnvironment: "live",
			PaidCurrency: "CNY", PaidCurrencyExponent: 2, PaidAmountMinor: 10000,
			Status: common.TopUpStatusSuccess, CreateTime: now - 3700, CompleteTime: now - 3500}
		create(db, "synthetic topup history", &topup)
		topupIDs = append(topupIDs, topup.Id)
		if index < 2 {
			invoice, err := model.SubmitCustomerInvoice(context.Background(), memberID, policy, model.CustomerInvoiceInput{
				IdempotencyKey: reference, OrderIDs: []int{topup.Id}, InvoiceType: "ordinary", TitleType: "company",
				Title: "本地验收测试公司", TaxID: "TEST00000000000123", Email: userRows["member"].Email, Category: "technical_service"})
			require("invoice application", err)
			invoiceIDs = append(invoiceIDs, invoice.ID)
			if index == 1 {
				_, err = model.ClaimCustomerInvoice(context.Background(), rootID, policy, invoice.ID)
				require("invoice processing claim", err)
			}
		}
	}
	identities := make(map[string]model.AuthSessionIdentity)
	for _, name := range []string{"root", "agent"} {
		bundle, err := service.CreateLoginSession(userRows[name].Id, "password", "127.0.0.1", "Synthetic seeder workflow")
		require("workflow session "+name, err)
		identities[name] = model.AuthSessionIdentity{UserID: userRows[name].Id, SessionID: bundle.Session.SID,
			UserAuthVersion: 1, SessionVersion: 1}
	}
	create(db, "agent entitlement", &model.AgentProfile{UserID: agentID, Status: model.AgentProfileActive,
		Version: 1, UpdatedBy: rootID, Reason: "Synthetic local QA entitlement"})
	_, err = model.SetAgentSimpleStatus(identities["root"], model.AgentSimpleStatusRequest{RequestID: "qa-agent-activate",
		AgentUserID: agentID, Status: model.AgentSimpleStatusActive, Reason: "Synthetic local QA activation"})
	require("agent activation", err)
	_, err = model.AdjustAgentSimpleBalance(identities["root"], model.AgentSimpleAdjustmentRequest{
		RequestID: "qa-agent-funding", AgentUserID: agentID, Delta: 100 * quotaUnit, Reason: "Synthetic local QA opening balance"})
	require("agent balance", err)
	create(db, "agent payment fee", &model.AgentSimplePaymentFee{PaymentMethod: "alipay", FeeBPS: 100,
		Enabled: true, Version: 1, UpdatedBy: rootID, UpdatedAt: now})
	code, err := model.CreateAgentSimpleCode(identities["agent"], model.AgentSimpleCodeRequest{
		RequestID: "qa-agent-code", Name: "QA 兑换码", Quota: quotaUnit, Mode: model.AgentSimpleCodeDirect,
		ExpiresAt: now + 7*86400})
	require("agent code workflow", err)
	paymentToken := hex.EncodeToString(randomBytes(32))
	payment, err := model.CreateAgentSimplePaymentOrder(identities["agent"], model.AgentSimplePaymentRequest{
		RequestID: "qa-agent-payment", Name: "QA 生图额度", Quota: quotaUnit, SalePriceFen: 1000,
		PaymentMethod: "alipay", FeeVersion: 1}, "QA-PUBLIC-PAYMENT", paymentToken, "QA-PAYMENT-TRADE",
		"/__qa/provider/pay", `{"synthetic":true}`, mainURL)
	require("agent payment workflow", err)
	for _, identity := range identities {
		_, err = model.RevokeUserSession(identity.UserID, identity.SessionID, "fixture_workflow_complete")
		require("close fixture-only session", err)
	}
	totp := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(randomBytes(20))
	create(db, "TOTP credential", &model.TwoFA{UserId: userRows["mfa"].Id, Secret: totp, IsEnabled: true})
	users["mfa"]["totp_secret"] = totp
	resetURLs := make(map[string]string, 2)
	for i, name := range []string{"reset", "reset_alias"} {
		delivery, err := model.IssuePasswordRecovery(context.Background(), userRows[name].Email, 6*time.Hour)
		require("recovery flow "+name, err)
		path := "/reset"
		if i == 1 {
			path = "/user/reset"
		}
		query := url.Values{"email": {delivery.Email}, "token": {delivery.Token}}
		resetURLs[name] = mainURL + path + "?" + query.Encode()
	}
	manifest := map[string]any{"schema": 1, "synthetic_only": true, "base_url": mainURL,
		"setup_url": os.Getenv("QA_SETUP_URL"), "users": users, "keys": keys,
		"records": map[string]any{"model_id": "gpt-image-1", "model_metadata_id": modelIDs["gpt-image-1"],
			"model_ids": modelIDs, "channel_id": channelID, "pool_channel_id": poolID, "vendor_id": vendor.Id,
			"task_id": task.ID, "drawing_id": drawing.Id, "support_ticket_id": ticket.ID,
			"subscription_plan_id": plan.Id, "partner_application_id": partner.ID, "invoice_ids": invoiceIDs,
			"topup_ids": topupIDs, "agent_code_id": code.Id, "payment_public_id": payment.PublicID,
			"payment_url": payment.CustomerURL, "payment_token": paymentToken, "plugin_key": "sora",
			"canvas_url": canvasURL, "canvas_callback": canvasURL + "/api/auth/callback",
			"reset_urls": resetURLs, "setup_url": os.Getenv("QA_SETUP_URL")}}
	raw, err := common.Marshal(manifest)
	require("encode private fixture manifest", err)
	file, err := os.OpenFile(os.Args[1], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	require("create private manifest", err)
	_, err = file.Write(raw)
	require("write private manifest", err)
	require("close private manifest", file.Close())
	fmt.Println("Created six local accounts, real workflow fixtures and a private browser manifest")
}
