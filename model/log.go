package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/pkg/privacy"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"

	"gorm.io/gorm"
)

func applyExplicitLogTextFilter(tx *gorm.DB, column string, value string) (*gorm.DB, error) {
	if value == "" {
		return tx, nil
	}
	if strings.Contains(value, "%") {
		condition, pattern, err := buildLogLikeCondition(column, value)
		if err != nil {
			return nil, err
		}
		return tx.Where(condition, pattern), nil
	}
	return tx.Where(column+" = ?", value), nil
}

func buildLogLikeCondition(column string, value string) (string, string, error) {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		pattern, err := sanitizeClickHouseLikePattern(value)
		if err != nil {
			return "", "", err
		}
		return column + " LIKE ?", pattern, nil
	}

	pattern, err := sanitizeLikePattern(value)
	if err != nil {
		return "", "", err
	}
	return column + " LIKE ? ESCAPE '!'", pattern, nil
}

func sanitizeClickHouseLikePattern(input string) (string, error) {
	input = strings.ReplaceAll(input, `\`, `\\`)
	input = strings.ReplaceAll(input, `_`, `\_`)

	if err := validateLikePattern(input); err != nil {
		return "", err
	}
	return input, nil
}

type Log struct {
	ErrorKind         string `json:"error_kind,omitempty" gorm:"-"`
	Id                int    `json:"id" gorm:"index:idx_created_at_id,priority:2;index:idx_user_id_id,priority:2"`
	UserId            int    `json:"user_id" gorm:"index;index:idx_user_id_id,priority:1"`
	CreatedAt         int64  `json:"created_at" gorm:"bigint;index:idx_created_at_id,priority:1;index:idx_created_at_type"`
	Type              int    `json:"type" gorm:"index:idx_created_at_type"`
	Content           string `json:"content"`
	Username          string `json:"username" gorm:"index;index:index_username_model_name,priority:2;default:''"`
	TokenName         string `json:"token_name" gorm:"index;default:''"`
	ModelName         string `json:"model_name" gorm:"index;index:index_username_model_name,priority:1;default:''"`
	Quota             int    `json:"quota" gorm:"default:0"`
	PromptTokens      int    `json:"prompt_tokens" gorm:"default:0"`
	CompletionTokens  int    `json:"completion_tokens" gorm:"default:0"`
	UseTime           int    `json:"use_time" gorm:"default:0"`
	IsStream          bool   `json:"is_stream"`
	ChannelId         int    `json:"channel" gorm:"index"`
	ChannelName       string `json:"channel_name" gorm:"->"`
	TokenId           int    `json:"token_id" gorm:"default:0;index"`
	Group             string `json:"group" gorm:"index"`
	Ip                string `json:"ip" gorm:"index;default:''"`
	RequestId         string `json:"request_id,omitempty" gorm:"type:varchar(64);index:idx_logs_request_id;default:''"`
	UpstreamRequestId string `json:"upstream_request_id,omitempty" gorm:"type:varchar(128);index:idx_logs_upstream_request_id;default:''"`
	Other             string `json:"other"`
}

// don't use iota, avoid change log type value
const (
	LogTypeUnknown = 0
	LogTypeTopup   = 1
	LogTypeConsume = 2
	LogTypeManage  = 3
	LogTypeSystem  = 4
	LogTypeError   = 5
	LogTypeRefund  = 6
	LogTypeLogin   = 7
)

func ensureLogRequestId(log *Log) {
	if log == nil {
		return
	}
	if log.RequestId == "" {
		log.RequestId = common.NewRequestId()
	}
	log.UpstreamRequestId = indexedUpstreamRequestID(log.UpstreamRequestId)
}

// A proxy can return a joined list of IDs in a single header. Preserve valid
// identifiers verbatim and keep oversized or invalid headers searchable without
// letting one value abort a whole batch (or the enclosing task transaction).
func indexedUpstreamRequestID(id string) string {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return id // String columns also contain historical unbounded IDs.
	}
	if len(id) <= 128*utf8.UTFMax && !strings.ContainsRune(id, 0) && utf8.ValidString(id) && utf8.RuneCountInString(id) <= 128 {
		return id
	}
	digest := sha256.Sum256([]byte(id))
	return "sha256:" + hex.EncodeToString(digest[:])
}

func createLog(log *Log) error {
	return createLogWithBillingMode(log, common.RequestBillingMode(nil).Mode)
}

func createLogWithBillingMode(log *Log, mode string) error {
	ensureLogRequestId(log)
	if mode == common.BillingModeSpeedFirst {
		enqueueSpeedLog(log)
		return nil
	}
	err := LOG_DB.Create(log).Error
	if err == nil {
		InvalidateLogStatistics(log.UserId)
	}
	return err
}

func clickHouseLogOrder(prefix string) string {
	return prefix + "created_at desc, " + prefix + "request_id desc"
}

func assignDisplayLogIds(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].Id = startIdx + i + 1
	}
}

func formatUserLogs(logs []*Log, startIdx int) {
	for i := range logs {
		failure := logs[i].classifyLogFailure()
		logs[i].ErrorKind = failure.Kind
		logs[i].ChannelName = ""
		logs[i].ChannelId = 0
		logs[i].UpstreamRequestId = ""
		logs[i].Content = formatUserLogContent(logs[i])
		logs[i].Other = formatLogOtherJSON(logs[i].Other, logOtherVisibilityUser)
		if failure.UpstreamBalanceExhausted {
			// Older consoles interpret insufficient_user_quota as a recharge
			// request. Project the standard upstream code for them too.
			logs[i].Content = privacy.SafeErrorText(502, "server_error")
			var other map[string]json.RawMessage
			if common.UnmarshalJsonStr(logs[i].Other, &other) == nil && other != nil {
				other["error_code"] = json.RawMessage(`"insufficient_quota"`)
				delete(other, logOtherContentPartsKey)
				if safe, err := common.Marshal(other); err == nil {
					logs[i].Other = string(safe)
				}
			}
		}
	}
	assignDisplayLogIds(logs, startIdx)
}

// Read codes before user projection strips provider diagnostics. Old
// records need no backfill and never expose their free-form reason.
func (log *Log) classifyLogFailure() privacy.Failure {
	if log == nil || log.Type != LogTypeError {
		return privacy.Failure{}
	}
	var fields struct {
		Status int    `json:"status_code"`
		Code   string `json:"error_code"`
		Type   string `json:"error_type"`
		Admin  struct {
			Code string `json:"error_code"`
		} `json:"admin_info"`
	}
	_ = common.UnmarshalJsonStr(log.Other, &fields)
	code := fields.Code
	if code == "" {
		code = fields.Admin.Code
	}
	if code == "" {
		code = fields.Type
	}
	source := "local"
	switch fields.Type {
	case "openai_error", "claude_error", "gemini_error":
		source = "upstream"
	case "new_api_error":
		switch code {
		case "bad_response_status_code", "bad_response_body", "bad_response", "read_response_body_failed", "do_request_failed":
			source = "upstream"
		}
	default:
		if log.ChannelId > 0 {
			source = "upstream"
		}
	}
	if strings.HasPrefix(code, "channel:") || log.ChannelId > 0 && strings.Contains(log.Content, "用户额度不足") {
		source = "upstream"
	}
	failure := privacy.ClassifyFailure(source, code, fields.Status, log.Content)
	// Keep this UI-specific recovery category out of routing and billing.
	if failure.Kind == "request" && fields.Status == 400 && (fields.Type == "claude_error" || fields.Type == "openai_error") {
		if details, ok := strings.CutPrefix(log.Content, "status_code=400, "); ok && privacy.ThinkingHistoryError(details) {
			failure.Kind = "thinking_signature"
		}
	}
	return failure
}

// Only recognized validation errors may contribute detail to user logs.
// Never expose raw stored diagnostics, including those from older gateways.
func formatUserLogContent(log *Log) string {
	if log == nil {
		return ""
	}
	if log.Type != LogTypeError {
		return log.Content
	}
	var stored struct {
		StatusCode int    `json:"status_code"`
		ErrorType  string `json:"error_type"`
	}
	if err := common.UnmarshalJsonStr(log.Other, &stored); err != nil {
		return privacy.SafeErrorText(0, "")
	}
	message, relayError := strings.CutPrefix(log.Content, "status_code=400, ")
	if relayError && stored.StatusCode == 400 && (stored.ErrorType == "openai_error" || stored.ErrorType == "claude_error") {
		if detail := privacy.PublicValidationMessage(message); detail != "" {
			return detail
		}
	}
	return privacy.SafeErrorText(stored.StatusCode, stored.ErrorType)
}

// FormatAdminLogs removes root-only diagnostics while retaining operational
// admin_info. Root callers must not pass their results through this formatter.
func FormatAdminLogs(logs []*Log) {
	for i := range logs {
		logs[i].ErrorKind = logs[i].classifyLogFailure().Kind
		logs[i].Other = formatLogOtherJSON(logs[i].Other, logOtherVisibilityAdmin)
	}
}

// FormatRootLogs normalizes legacy metadata into the current scoped shape
// without removing root-only diagnostics.
func FormatRootLogs(logs []*Log) {
	for i := range logs {
		logs[i].ErrorKind = logs[i].classifyLogFailure().Kind
		logs[i].Other = formatLogOtherJSON(logs[i].Other, logOtherVisibilityRoot)
	}
}

func GetLogByTokenId(tokenId int) (logs []*Log, err error) {
	order := "id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("")
	}
	err = LOG_DB.Model(&Log{}).Where("token_id = ?", tokenId).Order(order).Limit(common.MaxRecentItems).Find(&logs).Error
	formatUserLogs(logs, 0)
	return logs, err
}

func RecordLog(userId int, logType int, content *common.Message) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	other := NewLogOther()
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   other.setContent([]*common.Message{content}),
		Other:     other.JSONString(),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog(common.LogText("failed to record log: %s", err.Error()))
	}
}

// RecordLogWithAdminInfo stores operator metadata under other.admin_info and
// an optional, user-visible operation descriptor under other.op for localization.
func RecordLogWithAdminInfo(userId int, logType int, content string, adminInfo *AuditAdminInfo, operation *AuditOperation, request ...*gin.Context) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	if logType == LogTypeManage {
		var c *gin.Context
		if len(request) > 0 {
			c = request[0]
		}
		actorRole := 0
		if c != nil {
			actorRole = c.GetInt("role")
		}
		RecordAuditLog(c, AuditLog{UserId: userId, Username: username, ActorRole: actorRole, Category: AuditCategoryOperation, Content: content, Other: AuditOther{AdminInfo: adminInfo, Op: operation}, Success: true})
		return
	}
	if len(request) > 0 && request[0] != nil {
		log.RequestId = request[0].GetString(common.RequestIdKey)
	}
	if adminInfo != nil || operation != nil {
		data, err := common.Marshal(AuditOther{AdminInfo: adminInfo, Op: operation})
		if err != nil {
			common.SysError(common.LogText("failed to encode log admin info: %s", err.Error()))
			return
		}
		log.Other = string(data)
	}
	if err := createLog(log); err != nil {
		common.SysLog(common.LogText("failed to record log: %s", err.Error()))
	}
}

// RecordLoginLog writes new login events to the independent audit table.
// username 由调用方传入（登录流程已持有用户对象），避免额外的数据库查询。
// content 为英文兜底文本（用于导出）；action+params 供前端本地化渲染。
// other 包含 login_method、user_agent 等结构化信息。
func RecordLoginLog(userId, actorRole int, username string, content string, ip string, action string, params map[string]any, other AuditOther, request ...*gin.Context) {
	other.Op = &AuditOperation{Action: action, Params: params}
	var c *gin.Context
	if len(request) > 0 {
		c = request[0]
	}
	RecordAuditLog(c, AuditLog{UserId: userId, Username: username, ActorRole: actorRole, Category: AuditCategoryLogin, Action: action, Content: content, Ip: ip, Other: other, Success: true})
}

// RecordOperationAuditLog writes new operation/security events to the audit table.
// logUserId 为日志归属者，管理审计日志应归属实际操作者；目标资源/用户放入
// action params。username 内部按 logUserId 查询。content 为英文兜底文本（供导出使用）。
// action+params 写入 Other.op，供前端本地化渲染（普通用户可见，不含敏感信息）。
// adminInfo 存放操作者身份（写入 Other.admin_info，普通用户查询时剥离）；
// auditInfo 存放路由/方法/结果等中间件兜底信息（写入 Other.audit_info，普通用户查询时剥离）。
func RecordOperationAuditLog(logUserId, actorRole int, content string, ip string, action string, params map[string]any, adminInfo *AuditAdminInfo, auditInfo *AuditRequestInfo, request ...*gin.Context) {
	username, _ := GetUsernameById(logUserId, false)
	other := AuditOther{
		Op:        &AuditOperation{Action: action, Params: params},
		AdminInfo: adminInfo,
		AuditInfo: auditInfo,
	}
	var c *gin.Context
	if len(request) > 0 {
		c = request[0]
	}
	category := AuditCategoryOperation
	if adminInfo == nil {
		category = AuditCategorySecurity
	}
	status, success := 200, true
	if auditInfo != nil {
		status = auditInfo.Status
		success = auditInfo.Success
	}
	RecordAuditLog(c, AuditLog{UserId: logUserId, Username: username, ActorRole: actorRole, Category: category, Action: action, Content: content, Ip: ip, Status: status, Success: success, Other: other})
}

func RecordTopupLog(userId int, content *common.Message, callerIp string, paymentMethod string, callbackPaymentMethod string) {
	username, _ := GetUsernameById(userId, false)
	other := NewLogOther()
	other.MergeAdmin(map[string]any{
		"server_ip":               common.GetIp(),
		"node_name":               common.NodeName,
		"caller_ip":               callerIp,
		"payment_method":          paymentMethod,
		"callback_payment_method": callbackPaymentMethod,
		"version":                 common.Version,
	})
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeTopup,
		Content:   other.setContent([]*common.Message{content}),
		Ip:        callerIp,
		Other:     other.JSONString(),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog(common.LogText("failed to record topup log: %s", err.Error()))
	}
}

func RecordErrorLog(c *gin.Context, userId int, channelId int, modelName string, tokenName string, content string, tokenId int, useTimeSeconds int,
	isStream bool, group string, other *LogOther) {
	mode := common.GinRequestBillingMode(c).Mode
	if common.IsPrivateKeyDiagnosticLog(c) {
		content = "Key diagnostic relay request failed"
	}
	if mode != common.BillingModeSpeedFirst || common.DebugEnabled {
		logger.LogInfo(c, common.LogText("record error log: userId=%d, channelId=%d, modelName=%s, tokenName=%s, content=%s", userId, channelId, modelName, tokenName, common.LocalLogPreview(content)))
	}
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	otherStr := common.RedactPrivateKeyDiagnosticSecrets(c, other.JSONString())
	// 判断是否需要记录 IP
	needRecordIp := shouldRecordRequestLogIP(c, userId)
	log := &Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        common.GetTimestamp(),
		Type:             LogTypeError,
		Content:          content,
		PromptTokens:     0,
		CompletionTokens: 0,
		TokenName:        tokenName,
		ModelName:        modelName,
		Quota:            0,
		ChannelId:        channelId,
		TokenId:          tokenId,
		UseTime:          useTimeSeconds,
		IsStream:         isStream,
		Group:            group,
		Ip: func() string {
			if needRecordIp {
				return c.ClientIP()
			}
			return ""
		}(),
		RequestId:         requestId,
		UpstreamRequestId: common.RedactPrivateKeyDiagnosticSecrets(c, upstreamRequestId),
		Other:             otherStr,
	}
	err := createLogWithBillingMode(log, mode)
	if err != nil {
		logger.LogError(c, common.LogText("failed to record log: %s", err.Error()))
	}
}

type RecordConsumeLogParams struct {
	// BillingMode follows the request's original session. Empty callers use
	// the request context, never the default at the time a stream completes.
	BillingMode      string            `json:"-"`
	ChannelId        int               `json:"channel_id"`
	PromptTokens     int               `json:"prompt_tokens"`
	CompletionTokens int               `json:"completion_tokens"`
	ModelName        string            `json:"model_name"`
	TokenName        string            `json:"token_name"`
	Quota            int               `json:"quota"`
	Content          []*common.Message `json:"content"`
	TokenId          int               `json:"token_id"`
	UseTimeSeconds   int               `json:"use_time_seconds"`
	IsStream         bool              `json:"is_stream"`
	Group            string            `json:"group"`
	Other            *LogOther         `json:"other"`
}

func RecordConsumeLog(c *gin.Context, userId int, params RecordConsumeLogParams) {
	// Request plugin report hooks read what the request settled, whether or
	// not consume logs are kept.
	common.SetContextKey(c, constant.ContextKeyConsumeLog, &params)
	recordUsageLog(c, userId, params, LogTypeConsume)
}

// RecordUnsettledUsageLog retains delivered token usage for review without
// reporting an unconfirmed delta as a finalized wallet charge.
func RecordUnsettledUsageLog(c *gin.Context, userId int, params RecordConsumeLogParams) {
	if params.Other == nil {
		params.Other = NewLogOther()
	}
	params.Other.SetPublic("billing_status", "settlement_unconfirmed")
	params.Other.SetAdmin("billing_calculated_quota", params.Quota)
	params.Quota = 0
	params.Content = []*common.Message{common.NewMessage("Usage recorded; billing settlement is unconfirmed")}
	recordUsageLog(c, userId, params, LogTypeError)
}

func recordUsageLog(c *gin.Context, userId int, params RecordConsumeLogParams, logType int) {
	if !common.LogConsumeEnabled {
		return
	}
	mode := params.BillingMode
	if mode != common.BillingModeStrict && mode != common.BillingModeSpeedFirst {
		mode = common.GinRequestBillingMode(c).Mode
	}
	if mode != common.BillingModeSpeedFirst || common.DebugEnabled {
		logger.LogInfo(c, common.LogText("record consume log: userId=%d, params=%s", userId, common.GetJsonString(params)))
	}
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	createdAt := common.GetTimestamp()
	other := params.Other
	if other == nil {
		other = NewLogOther()
	}
	other.SetAdmin("accounting_mode", mode)
	content := common.RedactPrivateKeyDiagnosticSecrets(c, other.setContent(params.Content))
	otherStr := common.RedactPrivateKeyDiagnosticSecrets(c, other.JSONString())
	// 判断是否需要记录 IP
	needRecordIp := shouldRecordRequestLogIP(c, userId)
	log := &Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        createdAt,
		Type:             logType,
		Content:          content,
		PromptTokens:     params.PromptTokens,
		CompletionTokens: params.CompletionTokens,
		TokenName:        params.TokenName,
		ModelName:        params.ModelName,
		Quota:            params.Quota,
		ChannelId:        params.ChannelId,
		TokenId:          params.TokenId,
		UseTime:          params.UseTimeSeconds,
		IsStream:         params.IsStream,
		Group:            params.Group,
		Ip: func() string {
			if needRecordIp {
				return c.ClientIP()
			}
			return ""
		}(),
		RequestId:         requestId,
		UpstreamRequestId: common.RedactPrivateKeyDiagnosticSecrets(c, upstreamRequestId),
		Other:             otherStr,
	}
	err := createLogWithBillingMode(log, mode)
	if err != nil {
		logger.LogError(c, common.LogText("failed to record log: %s", err.Error()))
	}
	if logType == LogTypeConsume && common.DataExportEnabled && mode == common.BillingModeStrict {
		var cacheReadTokens, cacheCreationTokens int
		if other != nil {
			cacheReadTokens, _ = other.public["cache_tokens"].(int)
			// The settlement path already normalizes the cache creation total.
			// Do not add the 5m/1h breakdown again or infer tokens from prices.
			cacheCreationTokens, _ = other.public["cache_write_tokens"].(int)
		}
		LogQuotaData(QuotaDataLogParams{
			UserID:              userId,
			Username:            username,
			ModelName:           params.ModelName,
			Quota:               params.Quota,
			CreatedAt:           createdAt,
			TokenUsed:           params.PromptTokens + params.CompletionTokens,
			CacheReadTokens:     int64(cacheReadTokens),
			CacheCreationTokens: int64(cacheCreationTokens),
			UseGroup:            params.Group,
			TokenID:             params.TokenId,
			ChannelID:           params.ChannelId,
			NodeName:            common.NodeName,
		})
	}
}

// Relay authentication already loaded the user's privacy preference. Reuse
// that snapshot in speed mode, avoiding another Redis/PG read just for logging.
// Missing or differently owned contexts default to not recording an IP.
func shouldRecordRequestLogIP(c *gin.Context, userID int) bool {
	if common.GinRequestBillingMode(c).IsSpeed() {
		if c == nil || c.GetInt("id") != userID {
			return false
		}
		setting, ok := common.GetContextKeyType[dto.UserSetting](c, constant.ContextKeyUserSetting)
		return ok && setting.RecordIpLog
	}
	setting, err := GetUserSetting(userID, false)
	return err == nil && setting.RecordIpLog
}

type RecordTaskBillingLogParams struct {
	// BillingMode is copied from the persisted task's financial identity.
	// Legacy callers without a mode retain strict accounting unless their
	// original speed operation ID identifies the asynchronous producer.
	BillingMode       string
	Username          string
	TokenName         string
	RequestID         string
	UpstreamRequestID string
	IP                string

	// OperationID links this non-authoritative display log to a committed
	// financial receipt. It never authorizes or replays a money operation.
	OperationID string
	UserId      int
	LogType     int
	Content     []*common.Message
	ChannelId   int
	ModelName   string
	Quota       int
	TokenId     int
	Group       string
	Other       *LogOther
	NodeName    string // 任务发起节点；为空时回退当前节点
}

func RecordTaskBillingLog(params RecordTaskBillingLogParams) {
	if params.LogType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	mode := params.BillingMode
	if mode != common.BillingModeStrict && mode != common.BillingModeSpeedFirst {
		mode = common.BillingModeStrict
		if strings.HasPrefix(params.OperationID, "speed:") {
			mode = common.BillingModeSpeedFirst
		}
	}
	username := params.Username
	if username == "" && mode == common.BillingModeStrict {
		username, _ = GetUsernameById(params.UserId, false)
	}
	tokenName := params.TokenName
	if tokenName == "" && params.TokenId > 0 && mode == common.BillingModeStrict {
		if token, err := GetTokenById(params.TokenId); err == nil {
			tokenName = token.Name
		}
	}
	createdAt := common.GetTimestamp()
	other := params.Other
	if other == nil {
		other = NewLogOther()
	}
	other.SetAdmin("accounting_mode", mode)
	if params.OperationID != "" {
		other.SetAdmin("financial_operation_id", params.OperationID)
	}
	log := &Log{
		UserId:    params.UserId,
		Username:  username,
		CreatedAt: createdAt,
		Type:      params.LogType,
		Content:   other.setContent(params.Content),
		TokenName: tokenName,
		ModelName: params.ModelName,
		Quota:     params.Quota,
		ChannelId: params.ChannelId,
		TokenId:   params.TokenId,
		Group:     params.Group,
		Other:     other.JSONString(),
	}
	if params.RequestID != "" {
		log.RequestId = params.RequestID
	} else if params.OperationID != "" {
		log.RequestId = BillingTokenFingerprint(params.OperationID)
	}
	log.UpstreamRequestId, log.Ip = params.UpstreamRequestID, params.IP
	err := createLogWithBillingMode(log, mode)
	if err != nil {
		common.SysLog(common.LogText("failed to record task billing log: %s", err.Error()))
	}
	if params.LogType == LogTypeConsume && common.DataExportEnabled && mode == common.BillingModeStrict {
		nodeName := params.NodeName
		if nodeName == "" {
			nodeName = common.NodeName
		}
		LogQuotaData(QuotaDataLogParams{
			UserID:    params.UserId,
			Username:  username,
			ModelName: params.ModelName,
			Quota:     params.Quota,
			CreatedAt: createdAt,
			UseGroup:  params.Group,
			TokenID:   params.TokenId,
			ChannelID: params.ChannelId,
			NodeName:  nodeName,
		})
	}
}

// LogFilter is the usage-log search shared by lists, exports and statistics.
// UserId is an exact ID filter, independent of Username (both intersect).
// Self endpoints bind UserId from authentication and omit Username/Channel.
type LogFilter struct {
	IncludeSelfCounts bool
	// Only list requests may opt out of an exact count (total = -1).
	SkipTotal         bool
	Type              int
	StartTimestamp    int64
	EndTimestamp      int64
	ModelName         string
	UserId            int
	Username          string
	TokenName         string
	Channel           int
	Group             string
	RequestId         string
	UpstreamRequestId string
}

func (f LogFilter) apply(tx *gorm.DB) (*gorm.DB, error) {
	var err error
	if f.UserId != 0 {
		tx = tx.Where("logs.user_id = ?", f.UserId)
	}
	if f.Type != LogTypeUnknown {
		tx = tx.Where("logs.type = ?", f.Type)
	}
	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", f.ModelName); err != nil {
		return nil, err
	}
	if tx, err = applyExplicitLogTextFilter(tx, "logs.username", f.Username); err != nil {
		return nil, err
	}
	if f.TokenName != "" {
		tx = tx.Where("logs.token_name = ?", f.TokenName)
	}
	if f.RequestId != "" {
		tx = tx.Where("logs.request_id = ?", f.RequestId)
	}
	if f.UpstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", indexedUpstreamRequestID(f.UpstreamRequestId))
	}
	if f.StartTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", f.StartTimestamp)
	}
	if f.EndTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", f.EndTimestamp)
	}
	if f.Channel != 0 {
		tx = tx.Where("logs.channel_id = ?", f.Channel)
	}
	if f.Group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", f.Group)
	}
	return tx, nil
}

// PostgreSQL parallel bitmap scans can exhaust a container's /dev/shm when
// several dashboards refresh at once. Limit only the log aggregate, on the
// same connection even through transaction pooling. Keep all caller scopes.
func runLogAggregate(db *gorm.DB, query func(*gorm.DB) error) error {
	if !common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		return query(db)
	}
	_, nested := db.Statement.ConnPool.(gorm.TxCommitter)
	return db.Transaction(func(tx *gorm.DB) error {
		settings := tx.Session(&gorm.Session{NewDB: true})
		var previous string
		if nested {
			if err := settings.Raw("SHOW max_parallel_workers_per_gather").Scan(&previous).Error; err != nil {
				return err
			}
		}
		if err := settings.Exec("SET LOCAL max_parallel_workers_per_gather = 0").Error; err != nil {
			return err
		}
		if err := query(tx); err != nil {
			return err
		}
		if nested {
			return settings.Exec("SELECT set_config('max_parallel_workers_per_gather', ?, true)", previous).Error
		}
		return nil
	}, &sql.TxOptions{ReadOnly: true})
}

func logPageTotal(tx *gorm.DB, skipTotal bool) (int64, error) {
	if skipTotal {
		return -1, nil
	}
	var total int64
	err := runLogAggregate(tx.Session(&gorm.Session{}), func(db *gorm.DB) error {
		return db.Model(&Log{}).Count(&total).Error
	})
	return total, err
}

func GetAllLogs(filter LogFilter, startIdx int, num int) (logs []*Log, total int64, err error) {
	return GetAllLogsWithContext(context.Background(), filter, startIdx, num)
}

// GetAllLogsWithContext ties the count, page and channel lookups to the caller.
// An interrupted lookup cannot publish the page's partial data or total.
func GetAllLogsWithContext(ctx context.Context, filter LogFilter, startIdx int, num int) ([]*Log, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	logs, total, err := getAllLogs(ctx, filter, startIdx, num)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, 0, ctxErr
	}
	return logs, total, err
}

func getAllLogs(ctx context.Context, filter LogFilter, startIdx int, num int) (logs []*Log, total int64, err error) {
	tx, err := filter.apply(LOG_DB.WithContext(ctx))
	if err != nil {
		return nil, 0, err
	}
	total, err = logPageTotal(tx, filter.SkipTotal)
	if err != nil {
		return nil, 0, err
	}
	order := "logs.created_at desc, logs.id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	err = tx.Order(order).Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		return nil, 0, err
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		assignDisplayLogIds(logs, startIdx)
	}

	channelIds := types.NewSet[int]()
	for _, log := range logs {
		if log.ChannelId != 0 {
			channelIds.Add(log.ChannelId)
		}
	}

	if channelIds.Len() > 0 {
		var channels []struct {
			Id   int    `gorm:"column:id"`
			Name string `gorm:"column:name"`
		}
		if common.MemoryCacheEnabled {
			// Cache get channel
			for _, channelId := range channelIds.Items() {
				if err := ctx.Err(); err != nil {
					return nil, 0, err
				}
				if cacheChannel, err := CacheGetChannel(channelId); err == nil {
					channels = append(channels, struct {
						Id   int    `gorm:"column:id"`
						Name string `gorm:"column:name"`
					}{
						Id:   channelId,
						Name: cacheChannel.Name,
					})
				}
			}
		} else {
			// Bulk query channels from DB
			if err = DB.WithContext(ctx).Table("channels").Select("id, name").Where("id IN ?", channelIds.Items()).Find(&channels).Error; err != nil {
				return logs, total, err
			}
		}
		channelMap := make(map[int]string, len(channels))
		for _, channel := range channels {
			channelMap[channel.Id] = channel.Name
		}
		for i := range logs {
			logs[i].ChannelName = channelMap[logs[i].ChannelId]
		}
	}

	return logs, total, err
}

func GetUserLogs(userId int, filter LogFilter, startIdx int, num int) (logs []*Log, total int64, err error) {
	tx, err := filter.apply(LOG_DB.Where("logs.user_id = ?", userId))
	if err != nil {
		return nil, 0, err
	}
	total, err = logPageTotal(tx, filter.SkipTotal)
	if err != nil {
		common.SysError(common.LogText("failed to count user logs: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to query logs")
	}
	order := "logs.id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	err = tx.Order(order).Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		common.SysError(common.LogText("failed to search user logs: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to query logs")
	}

	formatUserLogs(logs, startIdx)
	return logs, total, err
}

// StreamAllLogs calls fn with each log matching filter, newest first, as an
// administrator with role sees it. Rows are read one at a time, so an export
// never holds the whole result in memory.
func StreamAllLogs(ctx context.Context, filter LogFilter, role int, fn func(*Log) error) error {
	tx, err := filter.apply(LOG_DB.WithContext(ctx))
	if err != nil {
		return err
	}
	visibility := logOtherVisibilityAdmin
	if role >= common.RoleRootUser {
		visibility = logOtherVisibilityRoot
	}
	channelNames := make(map[int]string)
	return streamLogs(tx, "logs.created_at desc, logs.id desc", func(log *Log) error {
		if log.ChannelId != 0 {
			name, ok := channelNames[log.ChannelId]
			if !ok {
				if channel, err := CacheGetChannel(log.ChannelId); err == nil {
					name = channel.Name
				}
				channelNames[log.ChannelId] = name
			}
			log.ChannelName = name
		}
		log.Other = formatLogOtherJSON(log.Other, visibility)
		return fn(log)
	})
}

// StreamUserLogs is StreamAllLogs for one user's own logs, shaped like the
// user log list.
func StreamUserLogs(ctx context.Context, userId int, filter LogFilter, fn func(*Log) error) error {
	tx, err := filter.apply(LOG_DB.WithContext(ctx).Where("logs.user_id = ?", userId))
	if err != nil {
		return err
	}
	count := 0
	return streamLogs(tx, "logs.id desc", func(log *Log) error {
		formatUserLogs([]*Log{log}, count)
		count++
		return fn(log)
	})
}

func streamLogs(tx *gorm.DB, order string, fn func(*Log) error) error {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	rows, err := tx.Model(&Log{}).Order(order).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var log Log
		if err := LOG_DB.ScanRows(rows, &log); err != nil {
			return err
		}
		if err := fn(&log); err != nil {
			return err
		}
	}
	return rows.Err()
}

type Stat struct {
	Requests int64 `json:"-"`
	Errors   int64 `json:"-"`
	Quota    int   `json:"quota"`
	Rpm      int   `json:"rpm"`
	Tpm      int   `json:"tpm"`
}

func SumUsedQuota(filter LogFilter) (Stat, error) {
	return SumUsedQuotaAt(LOG_DB, filter, time.Now())
}

// SumUsedQuotaWithContext uses the same aggregate and sampling clock as the
// non-HTTP entry, but discards any partially read statistics on cancellation.
func SumUsedQuotaWithContext(ctx context.Context, filter LogFilter) (Stat, error) {
	if err := ctx.Err(); err != nil {
		return Stat{}, err
	}
	stat, err := SumUsedQuotaAt(LOG_DB.WithContext(ctx), filter, time.Now())
	if ctxErr := ctx.Err(); ctxErr != nil {
		return Stat{}, ctxErr
	}
	return stat, err
}

// SumUsedQuotaAt accepts the caller's context-bearing log DB and sampling time.
// This remains a read-only aggregate, never a source for balance decisions.
func SumUsedQuotaAt(db *gorm.DB, filter LogFilter, sampledAt time.Time) (stat Stat, err error) {
	if current, handled, queryErr := sumSpeedBillingStatAt(db, filter, sampledAt, false); handled {
		return current, queryErr
	}
	return sumDisplayLogQuotaAt(db, filter, sampledAt)
}

func sumDisplayLogQuotaAt(db *gorm.DB, filter LogFilter, sampledAt time.Time) (stat Stat, err error) {
	// Preserve the existing usage-stat contract: consume rows only, irrespective
	// of the displayed log type. All identity and request filters still apply.
	filter.Type = LogTypeConsume
	historical := db.Table("logs").Select("COALESCE(sum(quota), 0) quota")
	if filter.IncludeSelfCounts && filter.UserId > 0 {
		historical = historical.Select("COALESCE(sum(quota), 0) quota, count(*) AS requests, 0 AS errors")
		if constant.ErrorLogEnabled {
			filter.Type = LogTypeUnknown
			historical = historical.Where("logs.type IN ?", []int{LogTypeConsume, LogTypeError}).Select(
				"COALESCE(SUM(CASE WHEN logs.type = ? THEN quota ELSE 0 END), 0) AS quota, COUNT(CASE WHEN logs.type = ? THEN 1 END) AS requests, COUNT(CASE WHEN logs.type = ? THEN 1 END) AS errors", LogTypeConsume, LogTypeConsume, LogTypeError)
		}
	}
	tx, err := filter.apply(historical)
	if err != nil {
		return stat, err
	}

	// RPM/TPM describe the rolling last minute, not the selected historical
	// time range. Reuse the same identity/request filters for both queries.
	rateFilter := filter
	rateFilter.Type = LogTypeConsume
	rateFilter.StartTimestamp = sampledAt.Add(-60 * time.Second).Unix()
	rateFilter.EndTimestamp = 0
	rpmTpmQuery, err := rateFilter.apply(db.Table("logs").Select("count(*) rpm, COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0) tpm"))
	if err != nil {
		return stat, err
	}

	// On PostgreSQL each aggregate produces exactly one row. Keep each
	// filter and its independent time range intact in one aggregate
	// statement and one read snapshot. The planner can still choose an
	// index strategy separately for the historical and recent parts.
	if common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		err := runLogAggregate(db, func(conn *gorm.DB) error {
			return conn.Raw(`SELECT historical.*, recent.rpm, recent.tpm
				FROM (?) AS historical CROSS JOIN (?) AS recent`, tx, rpmTpmQuery).Scan(&stat).Error
		})
		if err != nil {
			common.SysError(common.LogText("failed to query log stat: %s", err.Error()))
			return stat, common.NewMessage("Failed to query statistics")
		}
		return stat, nil
	}

	// 执行查询
	if err := tx.Scan(&stat).Error; err != nil {
		common.SysError(common.LogText("failed to query log stat: %s", err.Error()))
		return stat, common.NewMessage("Failed to query statistics")
	}
	var rateStat struct {
		Rpm int
		Tpm int
	}
	if err := rpmTpmQuery.Scan(&rateStat).Error; err != nil {
		common.SysError(common.LogText("failed to query rpm/tpm stat: %s", err.Error()))
		return stat, common.NewMessage("Failed to query statistics")
	}
	stat.Rpm = rateStat.Rpm
	stat.Tpm = rateStat.Tpm

	return stat, nil
}

// SumRecentLogRateAt refreshes rolling rates without repeating a potentially
// expensive historical scan. Historical start/end never constrain these rates.
func SumRecentLogRateAt(db *gorm.DB, filter LogFilter, sampledAt time.Time) (stat Stat, err error) {
	if current, handled, queryErr := sumSpeedBillingStatAt(db, filter, sampledAt, true); handled {
		return current, queryErr
	}
	return sumRecentDisplayLogRateAt(db, filter, sampledAt)
}

func sumRecentDisplayLogRateAt(db *gorm.DB, filter LogFilter, sampledAt time.Time) (stat Stat, err error) {
	filter.Type = LogTypeConsume
	filter.StartTimestamp, filter.EndTimestamp = sampledAt.Add(-time.Minute).Unix(), 0
	tx, err := filter.apply(db.Table("logs").Select("count(*) rpm, COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0) tpm"))
	if err != nil {
		return stat, err
	}
	err = runLogAggregate(tx, func(db *gorm.DB) error { return db.Scan(&stat).Error })
	if err != nil {
		common.SysError(common.LogText("failed to query rpm/tpm stat: %s", err.Error()))
		return stat, common.NewMessage("Failed to query statistics")
	}
	return stat, nil
}

func SumUsedToken(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string) (token int) {
	tx := LOG_DB.Table("logs").Select("COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0)")
	if username != "" {
		tx = tx.Where("username = ?", username)
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if modelName != "" {
		tx = tx.Where("model_name = ?", modelName)
	}
	tx.Where("type = ?", LogTypeConsume).Scan(&token)
	return token
}

func CountOldLog(ctx context.Context, targetTimestamp int64) (int64, error) {
	var total int64
	if err := LOG_DB.WithContext(ctx).Model(&Log{}).Where("created_at < ?", targetTimestamp).Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

func DeleteOldLogBatch(ctx context.Context, targetTimestamp int64, limit int) (int64, error) {
	if limit <= 0 {
		limit = 100
	}
	if nil != ctx.Err() {
		return 0, ctx.Err()
	}

	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		// ClickHouse DELETE is a heavy mutation that rewrites data parts, so
		// per-batch mutations would be pathologically slow. Remove all matching
		// rows in a single synchronous mutation regardless of limit; the reported
		// count lets the caller's progress loop complete in one pass.
		total, err := CountOldLog(ctx, targetTimestamp)
		if err != nil {
			return 0, err
		}
		if total == 0 {
			return 0, nil
		}
		if err := LOG_DB.WithContext(ctx).Exec(
			"ALTER TABLE logs DELETE WHERE created_at < ? SETTINGS mutations_sync = 1",
			targetTimestamp,
		).Error; err != nil {
			return 0, err
		}
		InvalidateLogStatistics(0)
		return total, nil
	}

	var result *gorm.DB
	if common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		// PostgreSQL has no DELETE LIMIT, and its GORM dialect omits the
		// LIMIT clause from DELETE. Bound the ID selection inside the same
		// statement instead. Recheck the cutoff on the outer DELETE in case
		// a selected row was updated while this statement waited for its lock.
		ids := LOG_DB.WithContext(ctx).Model(&Log{}).Select("id").
			Where("created_at < ?", targetTimestamp).
			Order("created_at ASC").Order("id ASC").Limit(limit)
		result = LOG_DB.WithContext(ctx).Where("created_at < ?", targetTimestamp).
			Where("id IN (?)", ids).Delete(&Log{})
	} else {
		result = LOG_DB.WithContext(ctx).Where("created_at < ?", targetTimestamp).Limit(limit).Delete(&Log{})
	}
	if nil != result.Error {
		return 0, result.Error
	}
	if result.RowsAffected > 0 {
		InvalidateLogStatistics(0)
	}
	return result.RowsAffected, nil
}
