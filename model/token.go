package model

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/bytedance/gopkg/util/gopool"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

type Token struct {
	AutoTransfer       bool           `json:"auto_transfer" gorm:"not null;default:false"`
	PendingTransferID  int64          `json:"pending_transfer_id,omitempty" gorm:"not null;default:0"`
	DailyQuota         int            `json:"daily_quota" gorm:"type:bigint;not null;default:0"`
	DailyTrackedSince  int64          `json:"-" gorm:"not null;default:0"`
	DailyUsedQuota     int64          `json:"-" gorm:"-"`
	DailyResetAt       int64          `json:"-" gorm:"-"`
	CacheRevision      int64          `json:"-" gorm:"type:bigint;not null;default:1"`
	Id                 int            `json:"id"`
	UserId             int            `json:"user_id" gorm:"index"`
	Key                string         `json:"key" gorm:"type:varchar(128);uniqueIndex"`
	Status             int            `json:"status" gorm:"default:1"`
	Name               string         `json:"name" gorm:"index" `
	CreatedTime        int64          `json:"created_time" gorm:"bigint"`
	AccessedTime       int64          `json:"accessed_time" gorm:"bigint"`
	ExpiredTime        int64          `json:"expired_time" gorm:"bigint;default:-1"` // -1 means never expired
	RemainQuota        int            `json:"remain_quota" gorm:"default:0"`
	UnlimitedQuota     bool           `json:"unlimited_quota"`
	ModelLimitsEnabled bool           `json:"model_limits_enabled"`
	ModelLimits        string         `json:"model_limits" gorm:"type:text"`
	AllowIps           *string        `json:"allow_ips" gorm:"default:''"`
	UsedQuota          int            `json:"used_quota" gorm:"default:0"` // used quota
	Group              string         `json:"group" gorm:"default:''"`
	CrossGroupRetry    bool           `json:"cross_group_retry"` // 跨分组重试，仅auto分组有效
	AutoGroups         string         `json:"-" gorm:"type:text"`
	GroupRoutes        string         `json:"-" gorm:"type:text"` // 每个分组可用的模型，与 AutoGroups 逐项对应；仅 per_model 密钥使用
	SmartRouting       bool           `json:"smart_routing"`
	RoutingStrategy    string         `json:"routing_strategy" gorm:"size:32"`
	NoRetryWithinGroup bool           `json:"no_retry_within_group"`
	ProjectLabel       string         `json:"project_label" gorm:"size:400"`
	DeletedAt          gorm.DeletedAt `gorm:"index"`
	// 允许用此令牌查询所属用户的额度；新建令牌默认开启，已有令牌升级后保持关闭
	AllowUserQuotaQuery bool   `json:"allow_user_quota_query"`
	CacheExpiresAt      int64  `json:"-" gorm:"-"`
	CacheMAC            string `json:"-" gorm:"-"`
}

func ValidRoutingStrategy(strategy string) bool {
	switch strategy {
	case "", "auto", "success_rate", "price", "speed":
		return true
	default:
		return false
	}
}

func (token *Token) GetRoutingStrategy() string {
	if token.RoutingStrategy == "" {
		return "auto"
	}
	return token.RoutingStrategy
}

func (token *Token) ValidateRoutingSettings() error {
	if token.DailyQuota < 0 || token.DailyQuota > common.MaxWalletQuota {
		return common.NewMessage("Invalid parameters")
	}
	if token.UsesGroupRoutes() {
		if _, err := token.GetGroupRoutes(); err != nil {
			return common.NewMessage("Invalid routing strategy")
		}
	} else if !ValidRoutingStrategy(token.RoutingStrategy) {
		return common.NewMessage("Invalid routing strategy")
	}
	if utf8.RuneCountInString(token.ProjectLabel) > 100 {
		return common.NewMessage("Project label cannot exceed 100 characters")
	}
	return nil
}

func (token *Token) GetAutoGroups() ([]string, error) {
	if token.AutoGroups == "" {
		return nil, nil
	}
	var groups []string
	if err := common.UnmarshalJsonStr(token.AutoGroups, &groups); err != nil {
		return nil, err
	}
	return groups, nil
}

func (token *Token) SetAutoGroups(groups []string) error {
	if len(groups) == 0 {
		token.AutoGroups = ""
		return nil
	}
	data, err := common.Marshal(groups)
	if err != nil {
		return err
	}
	token.AutoGroups = string(data)
	return nil
}

func (token *Token) Clean() {
	token.Key = ""
}

func MaskTokenKey(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= 4 {
		return strings.Repeat("*", len(key))
	}
	if len(key) <= 8 {
		return key[:2] + "****" + key[len(key)-2:]
	}
	return key[:4] + "**********" + key[len(key)-4:]
}

func (token *Token) GetFullKey() string {
	return token.Key
}

func (token *Token) GetMaskedKey() string {
	return MaskTokenKey(token.Key)
}

func (token *Token) GetIpLimits() []string {
	// delete empty spaces
	//split with \n
	ipLimits := make([]string, 0)
	if token.AllowIps == nil {
		return ipLimits
	}
	cleanIps := strings.ReplaceAll(*token.AllowIps, " ", "")
	if cleanIps == "" {
		return ipLimits
	}
	ips := strings.SplitSeq(cleanIps, "\n")
	for ip := range ips {
		ip = strings.TrimSpace(ip)
		ip = strings.ReplaceAll(ip, ",", "")
		if ip != "" {
			ipLimits = append(ipLimits, ip)
		}
	}
	return ipLimits
}

// EffectiveStatus reports relay usability without mutating state. Persisted
// administrative and terminal states remain authoritative until explicitly enabled.
func (token *Token) EffectiveStatus(now int64) int {
	if token.PendingTransferID != 0 {
		return common.TokenStatusDisabled
	}
	if token.Status != common.TokenStatusEnabled {
		return token.Status
	}
	if token.ExpiredTime != -1 && token.ExpiredTime <= now {
		return common.TokenStatusExpired
	}
	if !token.UnlimitedQuota && token.RemainQuota <= 0 || token.DailyQuota > 0 && token.DailyResetAt > now && token.DailyUsedQuota >= int64(token.DailyQuota) {
		return common.TokenStatusExhausted
	}
	return common.TokenStatusEnabled
}

func userTokensQuery(userID int, statuses []int) *gorm.DB {
	query := DB.Model(&Token{}).Where("user_id = ?", userID)
	if len(statuses) > 0 {
		query = query.Where(`(CASE WHEN status <> ? THEN status
			WHEN expired_time <> -1 AND expired_time <= ? THEN ?
			WHEN (NOT unlimited_quota AND remain_quota <= 0) OR
    (daily_quota > 0 AND EXISTS (SELECT 1 FROM token_daily_usages AS d WHERE d.token_id=tokens.id AND d.day_start=? AND d.used>=tokens.daily_quota))
    THEN ? ELSE ? END) IN ?`,
			common.TokenStatusEnabled, common.GetTimestamp(), common.TokenStatusExpired,
			TokenQuotaDay(common.GetTimestamp()), common.TokenStatusExhausted, common.TokenStatusEnabled, statuses)
	}
	return query
}

func GetAllUserTokens(userId int, startIdx int, num int, statuses ...int) ([]*Token, error) {
	var tokens []*Token
	var err error
	err = userTokensQuery(userId, statuses).Order("id desc").Limit(num).Offset(startIdx).Find(&tokens).Error
	if err == nil {
		err = LoadTokenDailyUsage(context.Background(), tokens, common.GetTimestamp())
	}
	return tokens, err
}

// sanitizeLikePattern 校验并清洗用户输入的 LIKE 搜索模式。
// 规则：
//  1. 转义 ! 和 _（使用 ! 作为 ESCAPE 字符，兼容 MySQL/PostgreSQL/SQLite）
//  2. 连续的 % 合并为单个 %
//  3. 最多允许 2 个 %
//  4. 含 % 时（模糊搜索），去掉 % 后关键词长度必须 >= 2
//  5. 不含 % 时按精确匹配
func sanitizeLikePattern(input string) (string, error) {
	// 1. 先转义 ESCAPE 字符 ! 自身，再转义 _
	//    使用 ! 而非 \ 作为 ESCAPE 字符，避免 MySQL 中反斜杠的字符串转义问题
	input = strings.ReplaceAll(input, "!", "!!")
	input = strings.ReplaceAll(input, `_`, `!_`)

	if err := validateLikePattern(input); err != nil {
		return "", err
	}

	// 5. 无 % 时，精确全匹配
	return input, nil
}

func validateLikePattern(input string) error {
	// 1. 连续的 % 直接拒绝
	if strings.Contains(input, "%%") {
		return common.NewMessage("The search pattern cannot contain consecutive % wildcards")
	}

	// 2. 统计 % 数量，不得超过 2
	count := strings.Count(input, "%")
	if count > 2 {
		return common.NewMessage("The search pattern can contain at most 2 % wildcards")
	}

	// 3. 含 % 时，去掉 % 后关键词长度必须 >= 2
	if count > 0 {
		stripped := strings.ReplaceAll(input, "%", "")
		if len(stripped) < 2 {
			return common.NewMessage("Fuzzy search keywords must be at least 2 characters long")
		}
	}

	return nil
}

const searchHardLimit = 100

func SearchUserTokens(userId int, keyword string, token string, offset int, limit int, statuses ...int) (tokens []*Token, total int64, err error) {
	// model 层强制截断
	if limit <= 0 || limit > searchHardLimit {
		limit = searchHardLimit
	}
	if offset < 0 {
		offset = 0
	}

	if token != "" {
		token = strings.TrimPrefix(token, "sk-")
	}

	// 超量用户（令牌数超过上限）只允许精确搜索，禁止模糊搜索
	maxTokens := operation_setting.GetMaxUserTokens()
	hasFuzzy := strings.Contains(keyword, "%")
	if hasFuzzy {
		count, err := CountUserTokens(userId)
		if err != nil {
			common.SysLog(common.LogText("failed to count user tokens: %s", err.Error()))
			return nil, 0, common.NewMessage("Failed to get the token count")
		}
		if int(count) > maxTokens {
			return nil, 0, common.NewMessage("Token count exceeds the limit. Only exact search is allowed, do not use the % wildcard")
		}
	}

	baseQuery := userTokensQuery(userId, statuses)

	// 非空才加 LIKE 条件，空则跳过（不过滤该字段）
	if keyword != "" {
		keywordPattern, err := sanitizeLikePattern(keyword)
		if err != nil {
			return nil, 0, err
		}
		baseQuery = baseQuery.Where("name LIKE ? ESCAPE '!'", keywordPattern)
	}
	if token != "" {
		// Read access can verify complete supplied credentials but never inspect
		// secret substrings. Wildcards remain available for non-secret names.
		baseQuery = baseQuery.Where(commonKeyCol+" = ?", token)
	}

	// 先查匹配总数（用于分页，受 maxTokens 上限保护，避免全表 COUNT）
	err = baseQuery.Limit(maxTokens).Count(&total).Error
	if err != nil {
		common.SysError(common.LogText("failed to count search tokens: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search tokens")
	}

	// 再分页查数据
	err = baseQuery.Order("id desc").Offset(offset).Limit(limit).Find(&tokens).Error
	if err != nil {
		common.SysError(common.LogText("failed to search tokens: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search tokens")
	}
	return tokens, total, LoadTokenDailyUsage(context.Background(), tokens, common.GetTimestamp())
}

func ValidateUserToken(key string) (token *Token, err error) {
	token, err = ValidateUserTokenIdentity(key)
	if err != nil {
		return token, err
	}
	return token, ValidateUserTokenQuota(token)
}

// ValidateUserTokenIdentity retains credential status and expiry checks while
// separating the budget decision. A zero-budget enabled key can receive a local
// administrative reply, but a disabled/exhausted/expired key is never revived.
func ValidateUserTokenIdentity(key string) (token *Token, err error) {
	if key == "" {
		return nil, ErrTokenNotProvided
	}
	token, err = GetTokenByKey(key, false)
	if err == nil {
		if token.PendingTransferID != 0 || token.Status == common.TokenStatusExhausted ||
			token.Status == common.TokenStatusExpired ||
			token.Status != common.TokenStatusEnabled {
			return token, ErrTokenInvalid
		}
		if token.ExpiredTime != -1 && token.ExpiredTime <= common.GetTimestamp() {
			if !common.RedisEnabled {
				token.Status = common.TokenStatusExpired
				err := token.SelectUpdate()
				if err != nil {
					common.SysLog(common.LogText("failed to update token status%s", err.Error()))
				}
			}
			return token, ErrTokenInvalid
		}
		return token, nil
	}
	common.SysLog(common.LogText("ValidateUserToken: failed to get token: %s", err.Error()))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrTokenInvalid
	}
	return nil, fmt.Errorf("%w: %v", ErrDatabase, err)
}

func ValidateUserTokenQuota(token *Token) error {
	if token == nil {
		return ErrTokenInvalid
	}
	if token.DailyQuota > 0 {
		now := common.GetTimestamp()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := LoadTokenDailyUsage(ctx, []*Token{token}, now); err != nil {
			return ErrDatabase
		}
		if token.DailyUsedQuota >= int64(token.DailyQuota) {
			return ErrTokenDailyQuota
		}
	}
	if token.UnlimitedQuota || token.RemainQuota > 0 {
		return nil
	}
	if !common.RedisEnabled {
		token.Status = common.TokenStatusExhausted
		if err := token.SelectUpdate(); err != nil {
			common.SysLog(common.LogText("failed to update token status%s", err.Error()))
		}
	}
	return ErrTokenInvalid
}

func GetTokenByIds(id int, userId int) (*Token, error) {
	if id == 0 || userId == 0 {
		return nil, common.NewMessage("Token ID or user ID is empty")
	}
	token := Token{Id: id, UserId: userId}
	var err error = nil
	err = DB.First(&token, "id = ? and user_id = ?", id, userId).Error
	if err == nil {
		err = LoadTokenDailyUsage(context.Background(), []*Token{&token}, common.GetTimestamp())
	}
	return &token, err
}

func GetTokenById(id int) (*Token, error) {
	if id == 0 {
		return nil, errors.New("token id is empty")
	}
	token := Token{Id: id}
	var err error = nil
	err = DB.First(&token, "id = ?", id).Error
	return &token, err
}

func GetTokenByKey(key string, fromDB bool) (token *Token, err error) {
	if !fromDB && common.RedisEnabled {
		// Try Redis first
		token, err := cacheGetTokenByKey(key)
		if err == nil {
			return token, nil
		}
		// Don't return error - fall through to DB
	}
	token = &Token{}
	if !common.RedisEnabled {
		err = DB.Where(commonKeyCol+" = ?", key).First(token).Error
		return token, err
	}
	// Quota invalidation frequently makes only the hash cold. An established
	// permission floor needs no row-lock transaction: use the ordinary SQL read
	// and recheck its revision before returning/publishing. Permission uncertainty
	// alone takes the locked recovery path below.
	pending, revision := tokenPermissionKeys(key)
	if _, fenceErr := getPermissionCacheRevision(pending, revision); fenceErr == nil {
		if err = DB.Where(commonKeyCol+" = ?", key).First(token).Error; err != nil {
			return nil, err
		}
		if checkPermissionCacheRevision(pending, revision, token.CacheRevision) == nil {
			_, _ = cacheInitToken(*token)
			return token, nil
		}
	}
	if fromDB {
		return loadTokenAuthority(key, true)
	}
	return coalescePermissionRepair(pending,
		func() (*Token, error) { return cacheGetTokenByKey(key) },
		func(publish bool) (*Token, error) { return loadTokenAuthority(key, publish) })
}

func loadTokenAuthority(key string, publish bool) (*Token, error) {
	ctx, cancel := context.WithTimeout(context.Background(), permissionCacheReadTimeout)
	defer cancel()
	token := &Token{}
	var claim string
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where(commonKeyCol+" = ?", key).First(token).Error; err != nil {
			return err
		}
		if token.CacheRevision < 1 || token.CacheRevision > maxPermissionRevision {
			return ErrPermissionCacheStale
		}
		if publish {
			pending, _ := tokenPermissionKeys(key)
			claim, _ = claimPermissionCacheAuthority(ctx, pending)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if claim != "" {
		if _, err := publishTokenSnapshot(ctx, *token, claim); errors.Is(err, ErrPermissionCacheStale) {
			return nil, err
		} else if err != nil {
			return loadTokenAuthority(key, false)
		}
	}
	return token, nil
}

var ErrTokenSettingsChanged = common.NewMessage("Token settings changed; reload and try again")

var ErrCredentialWriteUnauthorized = errors.New("Unauthorized, insufficient privileges")

// Credential writes serialize with role changes on the owner's users row. HTTP
// callers must pass the auth version from their authenticated request, including
// when that value is zero (which is rejected). The optional form is retained for
// trusted internal callers; it still checks the live owner's role and status.
// Token metadata uses namespace -> owner -> token order, matching group rename
// and wallet settlement, while role changes use owner -> token.
func lockCredentialOwnerForWriteTx(tx *gorm.DB, userID int, expectedAuthVersion ...int64) error {
	if tx == nil || userID <= 0 || len(expectedAuthVersion) > 1 ||
		(len(expectedAuthVersion) == 1 && expectedAuthVersion[0] <= 0) {
		return ErrCredentialWriteUnauthorized
	}
	var user User
	if err := lockForUpdate(tx).Select("id", "role", "status", "auth_version").First(&user, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrCredentialWriteUnauthorized
		}
		return err
	}
	if user.Status != common.UserStatusEnabled || user.AuthVersion <= 0 ||
		(user.Role != common.RoleCommonUser && user.Role != common.RoleAgentUser && user.Role != common.RoleAdminUser && user.Role != common.RoleRootUser) ||
		(len(expectedAuthVersion) == 1 && user.AuthVersion != expectedAuthVersion[0]) {
		return ErrCredentialWriteUnauthorized
	}
	return nil
}

func (token *Token) Insert(expectedAuthVersion ...int64) error {
	return token.insert(tokenInsertOptions{}, expectedAuthVersion...)
}

// InsertAtGroupConfigVersion binds HTTP scope validation to the namespace lock.
func (token *Token) InsertAtGroupConfigVersion(authVersion, groupVersion int64) error {
	return token.insert(tokenInsertOptions{groupVersion: &groupVersion, enforceLimit: true}, authVersion)
}

// ErrTokenLimitReached matches, with errors.Is, the owner's token-limit
// failure. The error itself is the web console message with the limit.
var ErrTokenLimitReached = errors.New("maximum number of tokens reached")

type tokenLimitError struct{ *common.Message }

func (e tokenLimitError) Unwrap() []error { return []error{e.Message, ErrTokenLimitReached} }

// InsertBound creates a token for a trusted internal issuer that records the
// token in its own table. Under the owner lock, existing reports whether the
// issuer already holds a token; then nothing is created. Otherwise the token
// limit is enforced and bind runs in the same transaction as the insert: an
// error from bind rolls the token back, so no token is left unrecorded. The
// statements are not logged even in debug mode because the INSERT carries
// the full key.
func (token *Token) InsertBound(authVersion int64, existing func(tx *gorm.DB) (bool, error), bind func(tx *gorm.DB) error) error {
	if existing == nil || bind == nil {
		return errors.New("token binding callbacks are required")
	}
	return token.insert(tokenInsertOptions{enforceLimit: true, silent: true, existing: existing, afterCreate: bind}, authVersion)
}

type tokenInsertOptions struct {
	groupVersion *int64
	enforceLimit bool
	silent       bool
	existing     func(tx *gorm.DB) (bool, error)
	afterCreate  func(tx *gorm.DB) error
}

func (token *Token) insert(opts tokenInsertOptions, expectedAuthVersion ...int64) error {
	if err := token.ValidateRoutingSettings(); err != nil {
		return err
	}
	if token.DailyQuota > 0 {
		token.DailyTrackedSince = common.GetTimestamp()
	}
	db := DB
	if opts.silent {
		db = DB.Session(&gorm.Session{Logger: DB.Logger.LogMode(gormlogger.Silent)})
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := lockGroupNamespace(tx); err != nil {
			return err
		}
		if err := validateGroupConfigVersionTx(tx, opts.groupVersion); err != nil {
			return err
		}
		if err := lockCredentialOwnerForWriteTx(tx, token.UserId, expectedAuthVersion...); err != nil {
			return err
		}
		if opts.existing != nil {
			if found, err := opts.existing(tx); err != nil || found {
				return err
			}
		}
		if opts.enforceLimit {
			var count int64
			if err := tx.Model(&Token{}).Where("user_id = ?", token.UserId).Count(&count).Error; err != nil {
				return err
			}
			if maxTokens := operation_setting.GetMaxUserTokens(); count >= int64(maxTokens) {
				return tokenLimitError{common.NewMessage("Maximum number of tokens reached ({{max}})", map[string]any{"max": maxTokens})}
			}
		}
		if err := validateTokenGroupsForWriteTx(tx, token); err != nil {
			return err
		}
		if err := tx.Create(token).Error; err != nil {
			return err
		}
		if opts.afterCreate != nil {
			return opts.afterCreate(tx)
		}
		return nil
	})
}

// Update Make sure your token's fields is completed, because this will update non-zero values
func (token *Token) Update(expectedAuthVersion ...int64) (err error) {
	return token.updateWithGroupConfig(nil, nil, nil, expectedAuthVersion...)
}

func (token *Token) UpdateAtGroupConfigVersion(authVersion, groupVersion int64) error {
	return token.updateWithGroupConfig(&groupVersion, nil, nil, authVersion)
}

// UpdateFromSnapshotAtGroupConfigVersion preserves consumption committed after
// the controller read and rejects concurrent permission edits instead of
// restoring an earlier status or routing scope.
func (token *Token) UpdateFromSnapshotAtGroupConfigVersion(previous Token, authVersion, groupVersion int64, finiteEditMaximum *int) error {
	return token.updateWithGroupConfig(&groupVersion, &previous, finiteEditMaximum, authVersion)
}

func (token *Token) updateWithGroupConfig(groupVersion *int64, previous *Token, finiteEditMaximum *int, expectedAuthVersion ...int64) (err error) {
	if err := token.ValidateRoutingSettings(); err != nil {
		return err
	}
	var committedRevision int64
	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := lockGroupNamespace(tx); err != nil {
			return err
		}
		if err := validateGroupConfigVersionTx(tx, groupVersion); err != nil {
			return err
		}
		if err := lockCredentialOwnerForWriteTx(tx, token.UserId, expectedAuthVersion...); err != nil {
			return err
		}
		var current Token
		if err := lockForUpdate(tx).Where("id = ? AND user_id = ?", token.Id, token.UserId).First(&current).Error; err != nil {
			return err
		}
		if err := requireBillingLaneV1TokenDrainedTx(tx, current.UserId, current.Id); err != nil {
			return err
		}
		if current.PendingTransferID != 0 && (token.Status != common.TokenStatusDisabled || token.Group != current.Group || token.AutoTransfer != current.AutoTransfer) {
			return ErrTokenSettingsChanged
		}
		if previous != nil {
			if current.Id != previous.Id || current.UserId != previous.UserId ||
				current.CacheRevision != previous.CacheRevision {
				return ErrTokenSettingsChanged
			}
			if previous.RemainQuota > 0 && token.RemainQuota < math.MinInt+previous.RemainQuota ||
				previous.RemainQuota < 0 && token.RemainQuota > math.MaxInt+previous.RemainQuota {
				return ErrTokenSettingsChanged
			}
			delta := token.RemainQuota - previous.RemainQuota
			if delta > 0 && current.RemainQuota > math.MaxInt-delta ||
				delta < 0 && current.RemainQuota < math.MinInt-delta {
				return ErrTokenSettingsChanged
			}
			token.RemainQuota = current.RemainQuota + delta
			// A concurrent settlement may put an explicit limit adjustment out
			// of bounds. Never cap debt or resurrect a consumed balance.
			if finiteEditMaximum != nil && (token.RemainQuota < 0 || token.RemainQuota > *finiteEditMaximum) {
				return ErrTokenSettingsChanged
			}
			token.UsedQuota = current.UsedQuota
			token.AccessedTime = current.AccessedTime
		}
		// An owned snapshot metadata edit does not re-adopt its routing
		// scope. A legacy list (even a malformed one) can still be renamed
		// without making it runnable or repairing it behind the owner's back.
		if previous == nil || token.Group != current.Group || token.AutoGroups != current.AutoGroups || token.GroupRoutes != current.GroupRoutes || token.SmartRouting != current.SmartRouting {
			if err := validateTokenGroupsForWriteTx(tx, token); err != nil {
				return err
			}
		}
		if err := advanceTokenPermissionRevisionTx(tx, token.Id); err != nil {
			return err
		}
		committedRevision = current.CacheRevision + 1
		token.DailyTrackedSince = current.DailyTrackedSince
		if token.DailyQuota > 0 && token.DailyTrackedSince == 0 {
			token.DailyTrackedSince = common.GetTimestamp()
		}
		return tx.Model(token).Select("name", "status", "expired_time", "remain_quota", "unlimited_quota", "daily_quota", "daily_tracked_since", "auto_transfer",
			"model_limits_enabled", "model_limits", "allow_ips", "group", "cross_group_retry", "auto_groups", "group_routes",
			"allow_user_quota_query", "smart_routing", "routing_strategy", "no_retry_within_group", "project_label").Updates(token).Error
	})
	if err == nil {
		token.CacheRevision = committedRevision
	}
	return err
}

// UpdateStatusAtGroupConfigVersion changes only the key's status. Validation
// uses the locked current row so a toggle cannot restore consumed quota or
// overwrite a concurrent routing edit. The routing validator must be local and
// side-effect free; the group namespace remains locked throughout the call.
func (token *Token) UpdateStatusAtGroupConfigVersion(authVersion, groupVersion int64, validateRouting func(*Token) error) (int, error) {
	status := token.Status
	if status != common.TokenStatusEnabled && status != common.TokenStatusDisabled {
		return 0, common.NewMessage("Invalid token status")
	}
	return token.updateStatusForOwner(authVersion, &groupVersion, validateRouting, status)
}

func (token *Token) DisableForOwner(authVersion int64) (int, error) {
	return token.updateStatusForOwner(authVersion, nil, nil, common.TokenStatusDisabled)
}

func (token *Token) updateStatusForOwner(authVersion int64, groupVersion *int64, validateRouting func(*Token) error, status int) (int, error) {
	var current Token
	var previousStatus int
	err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		current, previousStatus, err = token.updateStatusForOwnerTx(tx, authVersion, groupVersion, validateRouting, status)
		return err
	})
	if err == nil {
		current.Status = status
		current.CacheRevision++
		*token = current
	}
	return previousStatus, err
}

// updateStatusForOwnerTx retains the original status writer's checks, lock order,
// revision mutation and errors in its caller's transaction. It does not COMMIT or
// mutate the receiver. Ordinary callers still use the wrapper above; only the
// dedicated, source-only lane fixture composes a same-transaction grant stop.
// A caller must enter before acquiring grant/owner locks (namespace -> User ->
// Key, or User -> Key for disable). No lane capability is exposed or enabled.
func (token *Token) updateStatusForOwnerTx(tx *gorm.DB, authVersion int64, groupVersion *int64, validateRouting func(*Token) error, status int) (current Token, previousStatus int, err error) {
	if groupVersion != nil {
		if err := lockGroupNamespace(tx); err != nil {
			return current, previousStatus, err
		}
		if err := validateGroupConfigVersionTx(tx, groupVersion); err != nil {
			return current, previousStatus, err
		}
	}
	if err := lockCredentialOwnerForWriteTx(tx, token.UserId, authVersion); err != nil {
		return current, previousStatus, err
	}
	if err := lockForUpdate(tx).Where("id = ? AND user_id = ?", token.Id, token.UserId).First(&current).Error; err != nil {
		return current, previousStatus, err
	}
	previousStatus = current.Status
	if status == common.TokenStatusEnabled {
		if current.PendingTransferID != 0 {
			return current, previousStatus, ErrTokenSettingsChanged
		}
		if err := requireBillingLaneV1TokenDrainedTx(tx, current.UserId, current.Id); err != nil {
			return current, previousStatus, err
		}
		if current.ExpiredTime != -1 && current.ExpiredTime <= common.GetTimestamp() {
			return current, previousStatus, common.NewMessage("Token has expired and cannot be enabled. Please modify the expiration time or set it to never expire")
		}
		if !current.UnlimitedQuota && current.RemainQuota <= 0 {
			return current, previousStatus, common.NewMessage("Token quota is exhausted and cannot be enabled. Please modify the remaining quota or set it to unlimited")
		}
		if err := validateTokenGroupsForWriteTx(tx, &current); err != nil {
			return current, previousStatus, err
		}
		if validateRouting != nil {
			if err := validateRouting(&current); err != nil {
				return current, previousStatus, err
			}
		}
	}
	if err := advanceTokenPermissionRevisionTx(tx, current.Id); err != nil {
		return current, previousStatus, err
	}
	return current, previousStatus, tx.Model(&current).Update("status", status).Error
}

func (token *Token) SelectUpdate() error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var current Token
		if err := lockForUpdate(tx).Select("id", "user_id", "cache_revision").First(&current, token.Id).Error; err != nil {
			return err
		}
		if token.Status == common.TokenStatusExhausted {
			if err := requireBillingLaneV1TokenDrainedTx(tx, current.UserId, current.Id); err != nil {
				return err
			}
		}
		// A delayed expiry/exhaustion write must not overwrite a newer disabled
		// state, which would make the old credential usable by read-only auth.
		if current.UserId != token.UserId || token.CacheRevision <= 0 || current.CacheRevision != token.CacheRevision {
			return ErrPermissionCacheStale
		}
		if err := advanceTokenPermissionRevisionTx(tx, token.Id); err != nil {
			return err
		}
		return tx.Model(token).Select("accessed_time", "status").Updates(token).Error
	})
}

func (token *Token) Delete() error                          { return token.deleteForOwner() }
func (token *Token) DeleteForOwner(authVersion int64) error { return token.deleteForOwner(authVersion) }

func (token *Token) deleteForOwner(authVersion ...int64) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if len(authVersion) != 0 {
			if err := lockCredentialOwnerForWriteTx(tx, token.UserId, authVersion...); err != nil {
				return err
			}
			if err := lockForUpdate(tx).Select("id").Where("user_id = ?", token.UserId).First(&Token{}, token.Id).Error; err != nil {
				return err
			}
		}
		if err := requireBillingLaneV1TokenDeletionDrainedTx(tx, token.UserId, token.Id); err != nil {
			return err
		}
		if err := advanceTokenPermissionRevisionTx(tx, token.Id); err != nil {
			return err
		}
		return tx.Delete(token).Error
	})
}

func (token *Token) IsModelLimitsEnabled() bool {
	return token.ModelLimitsEnabled
}

func (token *Token) GetModelLimits() []string {
	if token.ModelLimits == "" {
		return []string{}
	}
	return strings.Split(token.ModelLimits, ",")
}

func (token *Token) GetModelLimitsMap() map[string]bool {
	limits := token.GetModelLimits()
	limitsMap := make(map[string]bool)
	for _, limit := range limits {
		limitsMap[limit] = true
	}
	return limitsMap
}

func DisableModelLimits(tokenId int) error {
	token, err := GetTokenById(tokenId)
	if err != nil {
		return err
	}
	token.ModelLimitsEnabled = false
	token.ModelLimits = ""
	return token.Update()
}

func DeleteTokenById(id int, userId int) (err error) {
	// Why we need userId here? In case user want to delete other's token.
	if id == 0 || userId == 0 {
		return common.NewMessage("Token ID or user ID is empty")
	}
	token := Token{Id: id, UserId: userId}
	err = DB.Where(token).First(&token).Error
	if err != nil {
		return err
	}
	return token.Delete()
}

func IncreaseTokenQuota(tokenId int, key string, quota int) (err error) {
	if quota < 0 {
		return errors.New("quota cannot be negative")
	}
	if quota == 0 {
		return nil
	}
	return applyTokenQuotaDelta(tokenId, key, quota)
}

// IncreaseTokenQuotaForRefund preserves the official rc.46 cache/batch/SQL
// refund path. Non-refund settlement and compensation retain their existing API.
func IncreaseTokenQuotaForRefund(tokenId int, key string, quota int) (err error) {
	return IncreaseTokenQuotaForRefundWithCacheExecutor(tokenId, key, quota, nil)
}

// IncreaseTokenQuotaForRefundWithCacheExecutor lets the legacy refund observer
// account for the existing Redis callback. A non-nil executor must schedule
// it once, on the original pool, without waiting for its result or replaying
// it. A nil executor preserves the ordinary scheduling path. The callback's
// result is observation only and does not alter the batch or SQL result.
func IncreaseTokenQuotaForRefundWithCacheExecutor(tokenId int, key string, quota int, enqueue func(func() error)) error {
	if quota < 0 {
		return errors.New("quota cannot be negative")
	}
	if common.RedisEnabled {
		updateCache := func() error {
			// 守卫式增量：哈希不存在时跳过，由下次读取从数据库水合，
			// 绝不创建只有配额字段的残缺哈希。
			_, err := cacheApplyTokenQuotaDelta(tokenId, key, int64(quota))
			if err != nil {
				common.SysLog(common.LogText("failed to increase token quota: %s", err.Error()))
			}
			return err
		}
		if enqueue == nil {
			gopool.Go(func() { _ = updateCache() })
		} else {
			enqueue(updateCache)
		}
	}
	if common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeTokenQuota, tokenId, quota)
		return nil
	}
	return increaseTokenQuota(tokenId, quota)
}

func increaseTokenQuota(id int, quota int) error {
	return increaseTokenQuotaResult(id, quota).Error
}

func increaseTokenQuotaResult(id int, quota int) *gorm.DB {
	return DB.Model(&Token{}).Where("id = ?", id).Updates(
		map[string]any{
			"remain_quota":  gorm.Expr("remain_quota + ?", quota),
			"used_quota":    gorm.Expr("used_quota - ?", quota),
			"accessed_time": common.GetTimestamp(),
		},
	)
}

func DecreaseTokenQuota(id int, key string, quota int) (err error) {
	if quota < 0 {
		return errors.New("quota cannot be negative")
	}
	if quota == 0 {
		return nil
	}
	return applyTokenQuotaDelta(id, key, -quota)
}

// ApplyTokenQuotaDeltaTx updates token quota inside a caller-owned database
// transaction. delta follows the balance direction: positive refunds quota,
// negative consumes quota. The token cache is fenced before the database write
// so a rolled-back transaction leaves only a cold cache, never a stale value.
func ApplyTokenQuotaDeltaTx(tx *gorm.DB, id int, key string, delta int) error {
	if tx == nil {
		return errors.New("token quota transaction is nil")
	}
	if id <= 0 {
		return errors.New("token id must be positive")
	}
	if delta == 0 {
		return nil
	}
	query := tx.Session(&gorm.Session{NewDB: true})
	if tx.Statement.Unscoped {
		query = query.Unscoped()
	}
	var token Token
	if err := lockForUpdate(query).First(&token, id).Error; err != nil {
		return err
	}
	if token.Key != key {
		return errors.New("token quota identity mismatch")
	}
	return applyLockedTokenQuotaDeltaTx(tx, token, delta)
}

// applyLockedTokenQuotaDeltaTx requires the caller to have just read and locked
// this token in the SAME transaction and verified its authorized identity. Do
// not pass a cached snapshot or reuse the snapshot after another quota write.
// Reservations and finalization already hold that row lock, so repeating its
// SELECT here would only extend the time they hold the shared user's wallet.
func applyLockedTokenQuotaDeltaTx(tx *gorm.DB, token Token, delta int) error {
	if delta == 0 {
		return nil
	}
	// SQLite silently promotes overflowing INTEGER arithmetic to REAL. Check
	// both signed counters before SQL so all supported engines fail closed.
	if delta > 0 && (token.RemainQuota > math.MaxInt-delta || token.UsedQuota < math.MinInt+delta) ||
		delta < 0 && (token.RemainQuota < math.MinInt-delta || token.UsedQuota > math.MaxInt+delta) {
		return billingRefundReviewError("token_counter_bounds", "token quota counter is out of integer range")
	}
	ctx := tx.Statement.Context
	if err := invalidateTokenCacheForMutationContext(ctx, token.Key); err != nil {
		code, class := BillingRefundErrorCode(err)
		common.SysLog(fmt.Sprintf("failed to invalidate token quota cache before transaction: code=%s class=%s", code, class))
	}
	// A Redis socket deadline can expire before the context timer publishes
	// cancellation. Do not turn that elapsed transaction budget into a live
	// cache error and proceed with SQL. Unexpired Redis failures retain the
	// existing log-and-proceed policy.
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	// Unscoped() is a chainable GORM statement. Keep the UPDATE fresh on the
	// SAME transaction so the caller's SELECT cannot leak FROM/WHERE clauses.
	query := tx.Session(&gorm.Session{NewDB: true})
	if tx.Statement.Unscoped {
		query = query.Unscoped()
	}
	result := query.Model(&Token{}).Where("id = ?", token.Id).Updates(
		map[string]any{
			"remain_quota":  gorm.Expr("remain_quota + ?", delta),
			"used_quota":    gorm.Expr("used_quota - ?", delta),
			"accessed_time": common.GetTimestamp(),
		},
	)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("token quota update affected %d rows for token %d", result.RowsAffected, token.Id)
	}
	return nil
}

// SettleTokenQuotaDeltaTx accounts for an already-authorized request after the
// upstream work has run. Revoking its token must not cancel the owner's wallet
// settlement. Soft-deleted rows retain their counters without becoming usable;
// physically removed rows have no counters left to update. A surviving row must
// still match both the original owner and credential, including on deleted rows.
// Reservations must keep using the live-token-only path instead.
func SettleTokenQuotaDeltaTx(tx *gorm.DB, id, userID int, key string, delta int) error {
	if tx == nil || id <= 0 || userID <= 0 || key == "" {
		return errors.New("invalid authorized token settlement identity")
	}
	var token Token
	err := lockForUpdate(tx.Unscoped()).First(&token, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if token.UserId != userID || token.Key != key {
		return errors.New("token settlement identity mismatch")
	}
	return applyLockedTokenQuotaDeltaTx(tx.Unscoped(), token, delta)
}

// CountUserTokens returns total number of tokens for the given user, used for pagination
func CountUserTokens(userId int, statuses ...int) (int64, error) {
	var total int64
	err := userTokensQuery(userId, statuses).Count(&total).Error
	return total, err
}

// BatchDeleteTokens 删除指定用户的一组令牌，返回成功删除数量
func BatchDeleteTokens(ids []int, userId int, authVersion ...int64) (int, error) {
	if len(ids) == 0 {
		return 0, common.NewMessage("Token IDs cannot be empty")
	}

	tx := DB.Begin()
	if len(authVersion) != 0 {
		if err := lockCredentialOwnerForWriteTx(tx, userId, authVersion...); err != nil {
			tx.Rollback()
			return 0, err
		}
	}

	var tokens []Token
	if err := lockForUpdate(tx).Where("user_id = ? AND id IN (?)", userId, ids).Order("id").Find(&tokens).Error; err != nil {
		tx.Rollback()
		return 0, err
	}
	for _, token := range tokens {
		if err := requireBillingLaneV1TokenDrainedTx(tx, token.UserId, token.Id); err != nil {
			tx.Rollback()
			return 0, err
		}
		if err := advanceTokenPermissionRevisionTx(tx, token.Id); err != nil {
			tx.Rollback()
			return 0, err
		}
	}

	if err := tx.Where("user_id = ? AND id IN (?)", userId, ids).Delete(&Token{}).Error; err != nil {
		tx.Rollback()
		return 0, err
	}

	if err := tx.Commit().Error; err != nil {
		return 0, err
	}

	return len(tokens), nil
}

func GetTokenKeysByIds(ids []int, userId int) ([]Token, error) {
	var tokens []Token
	err := DB.Select("id", commonKeyCol).
		Where("user_id = ? AND id IN (?)", userId, ids).
		Find(&tokens).Error
	return tokens, err
}

// InvalidateUserTokensCache 清理指定用户所有令牌在 Redis 中的缓存，
// 配合 InvalidateUserCache 使用，可在用户被禁用/删除时立即阻断其令牌的请求。
// 下一次请求将从数据库重新加载令牌及用户状态，从而立即识别出被禁用的用户。
func InvalidateUserTokensCache(userId int) error {
	if !common.RedisEnabled {
		return nil
	}
	if userId <= 0 {
		return errors.New("invalid user id")
	}
	var tokens []Token
	if err := DB.Unscoped().
		Select("id", commonKeyCol).
		Where("user_id = ?", userId).
		Find(&tokens).Error; err != nil {
		return err
	}
	return invalidateTokensCache(tokens)
}

func invalidateTokensCache(tokens []Token) error {
	if !common.RedisEnabled {
		return nil
	}
	var firstErr error
	for _, t := range tokens {
		if t.Key == "" {
			continue
		}
		if err := invalidateTokenCacheForMutation(t.Key); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
