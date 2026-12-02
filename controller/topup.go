package controller

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/paymentcore"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

func GetTopUpInfo(c *gin.Context) {
	complianceConfirmed := operation_setting.IsPaymentComplianceConfirmed()

	// 获取支付方式
	payMethods := operation_setting.PayMethods
	if !complianceConfirmed {
		payMethods = []map[string]string{}
	}

	// 如果启用了 Stripe 支付，添加到支付方法列表
	if isStripeTopUpEnabled() {
		// 检查是否已经包含 Stripe
		hasStripe := false
		for _, method := range payMethods {
			if method["type"] == "stripe" {
				hasStripe = true
				break
			}
		}

		if !hasStripe {
			stripeMethod := map[string]string{
				"name":      "Stripe",
				"type":      "stripe",
				"color":     "#635BFF",
				"min_topup": strconv.Itoa(setting.StripeMinTopUp),
			}
			payMethods = append(payMethods, stripeMethod)
		}
	}

	// Waffo Pancake is displayed above the standard Waffo gateway.
	enableWaffoPancake := isWaffoPancakeTopUpEnabled()
	if enableWaffoPancake {
		hasWaffoPancake := false
		for _, method := range payMethods {
			if method["type"] == model.PaymentMethodWaffoPancake {
				hasWaffoPancake = true
				break
			}
		}

		if !hasWaffoPancake {
			payMethods = append(payMethods, map[string]string{
				"name":      "Waffo Pancake",
				"type":      model.PaymentMethodWaffoPancake,
				"color":     "#F97316",
				"min_topup": strconv.Itoa(setting.WaffoPancakeMinTopUp),
			})
		}
	}

	// 如果启用了 Waffo 支付，添加到支付方法列表
	enableWaffo := isWaffoTopUpEnabled()
	if enableWaffo {
		hasWaffo := false
		for _, method := range payMethods {
			if method["type"] == model.PaymentMethodWaffo {
				hasWaffo = true
				break
			}
		}

		if !hasWaffo {
			waffoMethod := map[string]string{
				"name":      "Waffo (Global Payment)",
				"type":      model.PaymentMethodWaffo,
				"color":     "#3B82F6",
				"min_topup": strconv.Itoa(setting.WaffoMinTopUp),
			}
			payMethods = append(payMethods, waffoMethod)
		}
	}

	data := gin.H{
		"enable_online_topup":              isEpayTopUpEnabled(),
		"enable_stripe_topup":              isStripeTopUpEnabled(),
		"enable_creem_topup":               isCreemTopUpEnabled(),
		"enable_waffo_topup":               enableWaffo,
		"enable_waffo_pancake_topup":       enableWaffoPancake,
		"enable_redemption":                complianceConfirmed,
		"payment_compliance_confirmed":     complianceConfirmed,
		"payment_compliance_terms_version": operation_setting.CurrentComplianceTermsVersion,
		"waffo_pay_methods": func() any {
			if enableWaffo {
				return setting.GetWaffoPayMethods()
			}
			return nil
		}(),
		"creem_products":          setting.CreemProducts,
		"pay_methods":             payMethods,
		"min_topup":               operation_setting.MinTopUp,
		"stripe_min_topup":        setting.StripeMinTopUp,
		"waffo_min_topup":         setting.WaffoMinTopUp,
		"waffo_pancake_min_topup": setting.WaffoPancakeMinTopUp,
		"amount_options":          operation_setting.GetPaymentSetting().AmountOptions,
		"discount":                operation_setting.GetPaymentSetting().AmountDiscount,
		"topup_link":              common.TopUpLink,
	}
	common.ApiSuccess(c, data)
}

type EpayRequest struct {
	ExpectedMinor int64  `json:"expected_minor,omitempty"`
	Amount        int64  `json:"amount"`
	PaymentMethod string `json:"payment_method"`
}

type AmountRequest struct {
	Amount int64 `json:"amount"`
}

const epayTradeNoRandomLength = 6

func buildEpayTradeNo(userID int, unixMillis int64, randomPart string) (string, error) {
	if userID <= 0 {
		return "", errors.New("用户 ID 必须大于 0")
	}
	if unixMillis <= 0 {
		return "", errors.New("订单时间必须大于 0")
	}
	if len(randomPart) != epayTradeNoRandomLength {
		return "", fmt.Errorf("订单随机串长度必须为 %d", epayTradeNoRandomLength)
	}
	for _, char := range randomPart {
		if (char < 'A' || char > 'Z') && (char < '0' || char > '9') {
			return "", errors.New("订单随机串只能包含大写字母和数字")
		}
	}

	tradeNo := fmt.Sprintf(
		"U%sT%s%s",
		strings.ToUpper(strconv.FormatInt(int64(userID), 36)),
		strings.ToUpper(strconv.FormatInt(unixMillis, 36)),
		randomPart,
	)
	if len(tradeNo) > 32 {
		return "", errors.New("支付订单号超过 32 个字符")
	}
	return tradeNo, nil
}

func GetEpayClient() *epay.Client {
	if operation_setting.PayAddress == "" || operation_setting.EpayId == "" {
		return nil
	}
	config := &epay.Config{
		PartnerID: operation_setting.EpayId,
		Key:       operation_setting.EpayKey,
	}
	paymentSetting := operation_setting.GetPaymentSetting()
	switch paymentSetting.EpaySignType {
	case operation_setting.EpaySignTypeRSA:
		config.SignType = epay.SignTypeRSA
		config.MerchantPrivateKey = paymentSetting.EpayMerchantPrivateKey
		config.PlatformPublicKey = paymentSetting.EpayPlatformPublicKey
	case "", operation_setting.EpaySignTypeMD5:
		if operation_setting.EpayKey == "" {
			return nil
		}
		config.SignType = epay.SignTypeMD5
	default:
		return nil
	}
	withUrl, err := epay.NewClient(config, operation_setting.PayAddress)
	if err != nil {
		return nil
	}
	return withUrl
}

func epayCallbackPartnerMatches(client *epay.Client, params map[string]string) bool {
	if client == nil || client.Config == nil {
		return false
	}
	if !strings.EqualFold(client.Config.SignType, epay.SignTypeRSA) {
		return true
	}
	expectedPID := client.Config.PartnerID
	if strings.TrimSpace(expectedPID) == "" {
		return false
	}
	return params["pid"] == expectedPID
}

func getPayMoney(amount int64, group string) decimal.Decimal {
	dAmount := decimal.NewFromInt(amount)
	// 充值金额以“展示类型”为准：
	// - USD/CNY: 前端传 amount 为金额单位；TOKENS: 前端传 tokens，需要换成 USD 金额
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		dAmount = dAmount.Div(dQuotaPerUnit)
	}

	topupGroupRatio := common.GetTopupGroupRatio(group)
	if topupGroupRatio == 0 {
		topupGroupRatio = 1
	}

	dTopupGroupRatio := decimal.NewFromFloat(topupGroupRatio)
	dPrice := decimal.NewFromFloat(operation_setting.Price)
	// apply optional preset discount by the original request amount (if configured), default 1.0
	discount := 1.0
	if ds, ok := operation_setting.GetPaymentSetting().AmountDiscount[int(amount)]; ok {
		if ds > 0 {
			discount = ds
		}
	}
	dDiscount := decimal.NewFromFloat(discount)

	payMoney := dAmount.Mul(dPrice).Mul(dTopupGroupRatio).Mul(dDiscount)

	// Quote once in whole fen; checkout, stored order and webhook must agree.
	money := payMoney.Round(2)
	// The legacy DB column is float64. Fail closed if it cannot store the
	// exact checkout cents; never create an unfulfillable order.
	if money.IsPositive() && strconv.FormatFloat(money.InexactFloat64(), 'f', 2, 64) != money.StringFixed(2) {
		return decimal.Zero
	}
	return money
}

func getMinTopup() int64 {
	minTopup := operation_setting.MinTopUp
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		dMinTopup := decimal.NewFromInt(int64(minTopup))
		dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		quota, err := common.WalletQuotaFromDecimalStrict(dMinTopup.Mul(dQuotaPerUnit))
		if err != nil {
			return common.MaxWalletQuota
		}
		minTopup = quota
	}
	return int64(minTopup)
}

func getTopUpQuota(amount int64) (int, error) {
	return paymentcore.TopUpQuota(amount)
}

func getMaxTopUpAmount() int64 {
	return paymentcore.MaxTopUpAmount()
}

func validateCreditedQuota(quota decimal.Decimal) (int, error) {
	return paymentcore.ValidateCreditedQuota(quota)
}

func validateTopUpQuota(amount int64) (int, error) {
	return paymentcore.ValidateTopUpQuota(amount)
}

func rejectInvalidCreditedQuota(c *gin.Context, userId int, quota decimal.Decimal) bool {
	return paymentcore.RejectInvalidCreditedQuota(c, userId, quota)
}

func rejectInvalidTopUpQuota(c *gin.Context, userId int, amount int64) bool {
	return paymentcore.RejectInvalidTopUpQuota(c, userId, amount)
}

func RequestEpay(c *gin.Context) {
	if !requirePaymentCompliance(c) {
		return
	}

	var req EpayRequest
	err := c.ShouldBindJSON(&req)
	if err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	if req.Amount < getMinTopup() {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": getMinTopup()}))
		return
	}
	id := c.GetInt("id")
	quotedQuota, err := validateTopUpQuota(req.Amount)
	if err == nil {
		err = model.ValidateTopUpQuotaCapacity(id, quotedQuota)
	}
	if err != nil {
		paymentError(c, err)
		return
	}

	guard, guardOK := beginControllerGroupConfigRead(c)
	if !guardOK {
		return
	}
	defer guard.Close()
	group, err := model.GetUserGroup(id, true)
	if err != nil {
		paymentError(c, common.NewMessage("Failed to get the user group"))
		return
	}
	payMoney := getPayMoney(req.Amount, group)
	if !finishControllerGroupConfigRead(c, guard) {
		return
	}
	if !payMoney.IsPositive() {
		paymentError(c, common.NewMessage("Payment amount is too low"))
		return
	}
	amountMinor := payMoney.Shift(2)
	if amountMinor.GreaterThan(decimal.NewFromInt(common.MaxWalletQuota)) {
		paymentError(c, common.NewMessage("Invalid top-up amount"))
		return
	}

	if !operation_setting.ContainsPayMethod(req.PaymentMethod) {
		paymentError(c, common.NewMessage("Payment method does not exist"))
		return
	}

	callBackAddress := service.GetCallbackAddress()
	returnUrl, _ := url.Parse(paymentReturnPath("/wallet"))
	notifyUrl, _ := url.Parse(callBackAddress + "/api/user/epay/notify")
	// The separate URL fails closed on older nodes, which ignore new JSON fields.
	intent := c.Param("intent")
	var tradeNo string
	if intent != "" {
		tradeNo, err = epayIntentTradeNo(id, intent)
		if err != nil {
			epayIntentError(c, http.StatusBadRequest, "invalid_intent")
			return
		}
		if req.ExpectedMinor != amountMinor.IntPart() {
			rejectEpayIntentBeforeCreate(c, "quote_changed")
			return
		}
	} else {
		tradeNo, err = buildEpayTradeNo(id, time.Now().UnixMilli(), strings.ToUpper(common.GetRandomString(epayTradeNoRandomLength)))
	}
	if err != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("易支付 生成订单号失败 user_id=%d error=%q", id, err.Error()))
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "生成支付订单失败"})
		return
	}
	client := GetEpayClient()
	if client == nil {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	if intent != "" {
		_, wanted, _ := strings.Cut(intent, ".")
		if ref := epayQuoteGatewayRef(client.BaseUrl.String(), client.Config.SignType); ref == "" || wanted != ref {
			rejectEpayIntentBeforeCreate(c, "gateway_changed")
			return
		}
	}
	uri, params, err := client.Purchase(&epay.PurchaseArgs{
		Type:           req.PaymentMethod,
		ServiceTradeNo: tradeNo,
		Name:           "API 账户余额充值",
		Money:          payMoney.StringFixed(2),
		Device:         epay.PC,
		NotifyUrl:      notifyUrl,
		ReturnUrl:      returnUrl,
	})
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Epay failed to start payment user_id=%d trade_no=%s payment_method=%s amount=%d error=%q", id, tradeNo, req.PaymentMethod, req.Amount, err.Error()))
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}
	if intent != "" {
		_, wanted, _ := strings.Cut(intent, ".")
		if ref := epayEndpointRef(uri); ref == "" || wanted != ref {
			rejectEpayIntentBeforeCreate(c, "gateway_changed")
			return
		}
	}
	amount := req.Amount
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		dAmount := decimal.NewFromInt(int64(amount))
		dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		amount = dAmount.Div(dQuotaPerUnit).IntPart()
	}
	topUp := &model.TopUp{
		UserId:                   id,
		Amount:                   amount,
		Money:                    payMoney.InexactFloat64(),
		TradeNo:                  tradeNo,
		PaymentMethod:            req.PaymentMethod,
		PaymentProvider:          model.PaymentProviderEpay,
		CreateTime:               time.Now().Unix(),
		Status:                   common.TopUpStatusPending,
		QuotedWalletQuota:        quotedQuota,
		QuotedPaymentMinor:       amountMinor.IntPart(),
		QuotedPaymentCurrency:    "CNY",
		QuotedPaymentScope:       client.Config.PartnerID,
		QuotedPaymentEnvironment: "live",
	}
	if intent != "" {
		var stored model.TopUp
		stored, err = persistEpayIntent(c.Request.Context(), topUp)
		if errors.Is(err, errEpayIntentConflict) {
			epayIntentError(c, http.StatusConflict, "intent_conflict")
			return
		}
		if err == nil && stored.Status != common.TopUpStatusPending {
			c.JSON(http.StatusOK, gin.H{"message": "success", "order_status": stored.Status, "trade_no": tradeNo})
			return
		}
	} else {
		err = topUp.Insert()
	}
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Epay failed to create top-up order user_id=%d trade_no=%s payment_method=%s amount=%d error=%q", id, tradeNo, req.PaymentMethod, req.Amount, err.Error()))
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}
	logger.LogInfo(c.Request.Context(), fmt.Sprintf("易支付 充值订单创建成功 user_id=%d trade_no=%s payment_method=%s amount=%d money=%s", id, tradeNo, req.PaymentMethod, req.Amount, payMoney.StringFixed(2)))
	reply := gin.H{"message": "success", "data": params, "url": uri}
	if intent != "" {
		reply["trade_no"] = tradeNo
		reply["order_status"] = common.TopUpStatusPending
	}
	c.JSON(http.StatusOK, reply)
}

// LockOrder 尝试对给定订单号加锁
func LockOrder(tradeNo string) {
	paymentcore.LockOrder(tradeNo)
}

// UnlockOrder 释放给定订单号的锁
func UnlockOrder(tradeNo string) {
	paymentcore.UnlockOrder(tradeNo)
}

func EpayNotify(c *gin.Context) {
	epayNotify(c, nil)
}

// The registered handler deliberately passes nil. A future trusted
// cutover may pass an exclusive ordinary-order binding; a selected scope
// must never fall through to another wallet/payment-code writer on error.
func epayNotify(c *gin.Context, scope laneEpayCallbackScope) {
	if !isEpayWebhookEnabled() {
		logger.LogWarn(c.Request.Context(), fmt.Sprintf("易支付 webhook 被拒绝 reason=webhook_disabled path=%q client_ip=%s", c.Request.URL.Path, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}

	var params map[string]string

	if c.Request.Method == "POST" {
		// POST 请求：从 POST body 解析参数
		if err := c.Request.ParseForm(); err != nil {
			logger.LogError(c.Request.Context(), fmt.Sprintf("易支付 webhook POST 表单解析失败 path=%q client_ip=%s error=%q", c.Request.URL.Path, c.ClientIP(), err.Error()))
			_, _ = c.Writer.Write([]byte("fail"))
			return
		}
		params = lo.Reduce(lo.Keys(c.Request.PostForm), func(r map[string]string, t string, i int) map[string]string {
			r[t] = c.Request.PostForm.Get(t)
			return r
		}, map[string]string{})
	} else {
		// GET 请求：从 URL Query 解析参数
		params = lo.Reduce(lo.Keys(c.Request.URL.Query()), func(r map[string]string, t string, i int) map[string]string {
			r[t] = c.Request.URL.Query().Get(t)
			return r
		}, map[string]string{})
	}
	if scope != nil && !singleValuedLaneEpayForm(c.Request) {
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	logger.LogInfo(c.Request.Context(), fmt.Sprintf("易支付 webhook 收到请求 path=%q client_ip=%s method=%s parameter_count=%d signature_present=%t", c.Request.URL.Path, c.ClientIP(), c.Request.Method, len(params), params["sign"] != ""))

	if len(params) == 0 {
		logger.LogWarn(c.Request.Context(), fmt.Sprintf("易支付 webhook 参数为空 path=%q client_ip=%s", c.Request.URL.Path, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	client := GetEpayClient()
	if client == nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("易支付 client 未初始化 path=%q client_ip=%s", c.Request.URL.Path, c.ClientIP()))
		_, err := c.Writer.Write([]byte("fail"))
		if err != nil {
			logger.LogError(c.Request.Context(), fmt.Sprintf("易支付 webhook 响应写入失败 path=%q client_ip=%s error=%q", c.Request.URL.Path, c.ClientIP(), err.Error()))
		}
		return
	}
	verifyInfo, err := client.Verify(params)
	if err != nil || !verifyInfo.VerifyStatus {
		if _, writeErr := c.Writer.Write([]byte("fail")); writeErr != nil {
			logger.LogError(c.Request.Context(), fmt.Sprintf("易支付 webhook 响应写入失败 path=%q client_ip=%s error=%q", c.Request.URL.Path, c.ClientIP(), writeErr.Error()))
		}
		if err != nil {
			logger.LogWarn(c.Request.Context(), fmt.Sprintf("易支付 webhook 验签失败 path=%q client_ip=%s verify_error=%q", c.Request.URL.Path, c.ClientIP(), err.Error()))
		} else {
			logger.LogWarn(c.Request.Context(), fmt.Sprintf("易支付 webhook 验签失败 path=%q client_ip=%s verify_status=false", c.Request.URL.Path, c.ClientIP()))
		}
		return
	}
	// Keep the fork's existing non-empty mismatch rejection (including MD5),
	// and require an exact, present partner ID for RSA on every callback path.
	merchant := params["pid"]
	if !epayCallbackPartnerMatches(client, params) || (merchant != "" && merchant != client.Config.PartnerID) {
		if _, writeErr := c.Writer.Write([]byte("fail")); writeErr != nil {
			logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to write response path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), writeErr.Error()))
		}
		logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook partner id mismatch path=%q client_ip=%s callback_pid=%q", c.Request.RequestURI, c.ClientIP(), merchant))
		return
	}
	logger.LogInfo(c.Request.Context(), fmt.Sprintf("易支付 webhook 验签成功 trade_no=%s callback_type=%s trade_status=%s callback_money=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, verifyInfo.TradeStatus, verifyInfo.Money, c.ClientIP()))

	if scope != nil {
		writeBoundLaneEpayAcknowledgement(c, scope, verifyInfo, params)
		return
	}

	if verifyInfo.TradeStatus == epay.StatusTradeSuccess {
		// Payment-code orders use the same verified provider callback but must not
		// enter the ordinary wallet top-up ledger.
		LockOrder(verifyInfo.ServiceTradeNo)
		defer UnlockOrder(verifyInfo.ServiceTradeNo)
		var paymentFacts []model.VerifiedPaymentFacts
		// Preserve the signed callback's actual merchant instead of replacing it
		// with current configuration. Promotional orders verify this against the
		// merchant pinned when the payable form was created.
		if fact, ok := model.NewVerifiedPaymentFacts(model.PaymentProviderEpay, params["trade_no"], params["pid"], "live", "CNY", verifyInfo.Money, false); ok {
			paymentFacts = append(paymentFacts, fact)
		}
		var simpleDone bool
		simpleErr := model.DB.Transaction(func(tx *gorm.DB) error {
			var settlementErr error
			simpleDone, settlementErr = model.SettleAgentSimplePaymentCallbackTx(tx, verifyInfo.ServiceTradeNo, verifyInfo.Type, verifyInfo.Money, common.GetTimestamp(), paymentFacts...)
			return settlementErr
		})
		if simpleErr == nil {
			if simpleDone {
				logger.LogInfo(c.Request.Context(), common.LogText("Epay duplicate payment-code callback ignored trade_no=%s callback_type=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP()))
			} else {
				logger.LogInfo(c.Request.Context(), common.LogText("Epay payment-code settled trade_no=%s callback_type=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP()))
			}
			if _, writeErr := c.Writer.Write([]byte("success")); writeErr != nil {
				logger.LogError(c.Request.Context(), common.LogText("Epay payment-code webhook response failed trade_no=%s client_ip=%s error=%q", verifyInfo.ServiceTradeNo, c.ClientIP(), writeErr.Error()))
			}
			return
		}
		if !errors.Is(simpleErr, model.ErrAgentSimplePaymentNotFound) {
			logger.LogWarn(c.Request.Context(), common.LogText("Epay payment-code settlement failed trade_no=%s client_ip=%s", verifyInfo.ServiceTradeNo, c.ClientIP()))
			_, _ = c.Writer.Write([]byte("fail"))
			return
		}
		// 进程内锁只是优化；重复/并发回调的正确性由 RechargeEpay 的
		// 数据库行锁 + 事务内状态校验保证（多实例部署下同样安全）。
		alreadyDone, err := model.RechargeEpay(verifyInfo.ServiceTradeNo, verifyInfo.Type, verifyInfo.Money, c.ClientIP(), paymentFacts...)
		if err != nil {
			switch {
			case errors.Is(err, model.ErrTopUpNotFound):
				logger.LogWarn(c.Request.Context(), fmt.Sprintf("易支付 回调订单不存在 trade_no=%s callback_type=%s callback_money=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, verifyInfo.Money, c.ClientIP()))
			case errors.Is(err, model.ErrPaymentMethodMismatch):
				logger.LogWarn(c.Request.Context(), common.LogText("Epay order payment gateway mismatch trade_no=%s callback_type=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP()))
			case errors.Is(err, model.ErrTopUpStatusInvalid):
				logger.LogWarn(c.Request.Context(), fmt.Sprintf("易支付 订单状态非法 trade_no=%s callback_type=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP()))
			case errors.Is(err, model.ErrPaymentAmountMismatch):
				logger.LogWarn(c.Request.Context(), fmt.Sprintf("易支付 回调金额与订单不一致 trade_no=%s callback_type=%s callback_money=%q client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, verifyInfo.Money, c.ClientIP()))
			default:
				logger.LogError(c.Request.Context(), common.LogText("Epay top-up processing failed trade_no=%s client_ip=%s error=%q", verifyInfo.ServiceTradeNo, c.ClientIP(), err.Error()))
			}
			if _, writeErr := c.Writer.Write([]byte("fail")); writeErr != nil {
				logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to write response trade_no=%s client_ip=%s error=%q", verifyInfo.ServiceTradeNo, c.ClientIP(), writeErr.Error()))
			}
			return
		}
		// Principal has committed before this bounded provider lookup. A failed
		// lookup leaves a durable pending reward and can be retried by its owner.
		if reviewErr := reviewNewUserBenefitPayment(c.Request.Context(), verifyInfo.ServiceTradeNo, 0); reviewErr != nil {
			logger.LogWarn(c.Request.Context(), "New user benefit reward review remains pending")
		}
		if alreadyDone {
			logger.LogInfo(c.Request.Context(), common.LogText("Epay duplicate callback ignored trade_no=%s callback_type=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP()))
		} else {
			logger.LogInfo(c.Request.Context(), common.LogText("Epay top-up succeeded trade_no=%s callback_type=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP()))
		}
	} else {
		logger.LogInfo(c.Request.Context(), fmt.Sprintf("易支付 webhook 忽略事件 trade_no=%s callback_type=%s trade_status=%s callback_money=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, verifyInfo.TradeStatus, verifyInfo.Money, c.ClientIP()))
	}
	if _, writeErr := c.Writer.Write([]byte("success")); writeErr != nil {
		logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to write response trade_no=%s client_ip=%s error=%q", verifyInfo.ServiceTradeNo, c.ClientIP(), writeErr.Error()))
	}
}

func RequestAmount(c *gin.Context) {
	var req AmountRequest
	err := c.ShouldBindJSON(&req)
	if err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}

	if req.Amount < getMinTopup() {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": getMinTopup()}))
		return
	}
	id := c.GetInt("id")
	if rejectInvalidTopUpQuota(c, id, req.Amount) {
		return
	}
	guard, guardOK := beginControllerGroupConfigRead(c)
	if !guardOK {
		return
	}
	defer guard.Close()
	group, err := model.GetUserGroup(id, true)
	if err != nil {
		paymentError(c, common.NewMessage("Failed to get the user group"))
		return
	}
	payMoney := getPayMoney(req.Amount, group)
	if !finishControllerGroupConfigRead(c, guard) {
		return
	}
	if !payMoney.IsPositive() {
		paymentError(c, common.NewMessage("Payment amount is too low"))
		return
	}
	response := gin.H{"message": "success", "data": payMoney.StringFixed(2)}
	if ref := epayQuoteGatewayRef(operation_setting.PayAddress, operation_setting.GetPaymentSetting().EpaySignType); ref != "" {
		response["epay_gateway"] = ref
	}
	c.JSON(http.StatusOK, response)
}

func GetUserTopUps(c *gin.Context) {
	userId := c.GetInt("id")
	pageInfo := common.GetPageQuery(c)
	keyword := c.Query("keyword")

	var (
		topups []*model.TopUp
		total  int64
		err    error
	)
	if keyword != "" {
		topups, total, err = model.SearchUserTopUps(userId, keyword, pageInfo)
	} else {
		topups, total, err = model.GetUserTopUps(userId, pageInfo)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(topups)
	common.ApiSuccess(c, pageInfo)
}

func GetRechargeHistory(c *gin.Context) {
	userID := c.GetInt("id")
	if userID <= 0 {
		c.Status(http.StatusUnauthorized)
		return
	}
	orderNo := strings.TrimSpace(c.Query("order_no"))
	method := c.Query("method")
	if !utf8.ValidString(orderNo) || utf8.RuneCountInString(orderNo) > 255 || strings.ContainsRune(orderNo, 0) ||
		!utf8.ValidString(method) || utf8.RuneCountInString(method) > 5+50 || strings.ContainsRune(method, 0) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	history, err := model.GetRechargeHistory(c.Request.Context(), userID, orderNo, method, common.GetPageQuery(c))
	if err != nil {
		common.SysError(common.LogText("Failed to load recharge history: %s", err.Error()))
		common.ApiError(c, common.NewMessage("Request failed"))
		return
	}
	common.ApiSuccess(c, history)
}

// GetAllTopUps 管理员获取全平台充值记录
func GetAllTopUps(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	keyword := c.Query("keyword")

	var (
		topups []*model.TopUp
		total  int64
		err    error
	)
	if keyword != "" {
		topups, total, err = model.SearchAllTopUps(keyword, pageInfo)
	} else {
		topups, total, err = model.GetAllTopUps(pageInfo)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(topups)
	common.ApiSuccess(c, pageInfo)
}

type AdminCompleteTopupRequest struct {
	TradeNo string `json:"trade_no"`
}

// AdminCompleteTopUp 管理员补单接口
func AdminCompleteTopUp(c *gin.Context) {
	var req AdminCompleteTopupRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.TradeNo == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	// 订单级互斥，防止并发补单
	LockOrder(req.TradeNo)
	defer UnlockOrder(req.TradeNo)

	if err := model.ManualCompleteTopUp(req.TradeNo, c.ClientIP()); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}
