package model

import (
	"database/sql"

	"gorm.io/gorm"
)

// readBillingLaneV1KeySnapshotTx runs after this operation's original group,
// owner/grant and dispatch-control fences. Every operation reads again in its
// own transaction; neither a prior operation nor an authentication cache can
// supply these authorization values. The installed mutation triggers retain
// the original grant/control fences, so no root User or Key lock is added.
func readBillingLaneV1KeySnapshotTx(tx *gorm.DB, cap billingLaneV1LabCapability, b billingLaneV1Binding, requireFinite bool) (User, Token, int64, error) {
	var user User
	var token Token
	var now int64
	if cap.runtime == nil {
		if !cap.isolatedFixture {
			return User{}, Token{}, 0, errBillingLaneV1Sealed
		}
		// Preserve the sealed fixture's original three-query behavior.
		fresh := func() *gorm.DB { return tx.Session(&gorm.Session{NewDB: true}) }
		if err := fresh().First(&user, b.UserID).Error; err != nil {
			return User{}, Token{}, 0, err
		}
		tokenQuery := fresh()
		if requireFinite {
			tokenQuery = tokenQuery.Where("unlimited_quota IS FALSE")
		}
		if err := tokenQuery.First(&token, b.TokenID).Error; err != nil {
			return User{}, Token{}, 0, err
		}
		if err := fresh().Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error; err != nil {
			return User{}, Token{}, 0, err
		}
		return user, token, now, nil
	}
	r := cap.runtime
	if !r.valid() || !ordinaryBillingAdmissionStandardPostgres(tx) || tx.Config.ConnPool != r.pool ||
		tx.Statement.Context == nil || tx.Statement.Context.Err() != nil {
		return User{}, Token{}, 0, ErrFundedLaneV1Unavailable
	}
	if native, ok := tx.Statement.ConnPool.(*sql.Tx); !ok || native == nil {
		return User{}, Token{}, 0, ErrFundedLaneV1Unavailable
	}
	// Only fields consumed by billingLaneV1CheckKeyAuthority are projected.
	// Explicit soft-delete predicates match GORM First. GORM's nullable scans
	// preserve the original zero/nil semantics of existing rows; Send also
	// retains its stricter SQL `unlimited_quota IS FALSE` condition.
	var row struct {
		UserID             int
		UserStatus         int
		UserAuthVersion    int64
		UserRevision       int64
		TokenID            int
		TokenUserID        int
		TokenKey           string
		TokenStatus        int
		TokenRevision      int64
		ExpiredTime        int64
		RemainQuota        int
		UnlimitedQuota     bool
		ModelLimitsEnabled bool
		ModelLimits        string
		AllowIps           *string
		TokenGroup         string
		CrossGroupRetry    bool
		AutoGroups         string
		SmartRouting       bool
		DatabaseNow        int64
	}
	result := tx.Session(&gorm.Session{NewDB: true}).Raw(`SELECT
 u.id AS user_id,u.status AS user_status,u.auth_version AS user_auth_version,u.cache_revision AS user_revision,
 t.id AS token_id,t.user_id AS token_user_id,t.key AS token_key,t.status AS token_status,t.cache_revision AS token_revision,
 t.expired_time,t.remain_quota,t.unlimited_quota,t.model_limits_enabled,t.model_limits,t.allow_ips,
 t."group" AS token_group,t.cross_group_retry,t.auto_groups,t.smart_routing,
 floor(extract(epoch FROM clock_timestamp()))::bigint AS database_now
 FROM public.users u CROSS JOIN public.tokens t
 WHERE u.id=? AND t.id=? AND u.deleted_at IS NULL AND t.deleted_at IS NULL
 AND (NOT ?::boolean OR t.unlimited_quota IS FALSE)`, b.UserID, b.TokenID, requireFinite).Scan(&row)
	if result.Error != nil {
		return User{}, Token{}, 0, result.Error
	}
	if result.RowsAffected != 1 {
		return User{}, Token{}, 0, gorm.ErrRecordNotFound
	}
	user = User{Id: row.UserID, Status: row.UserStatus, AuthVersion: row.UserAuthVersion, CacheRevision: row.UserRevision}
	token = Token{Id: row.TokenID, UserId: row.TokenUserID, Key: row.TokenKey, Status: row.TokenStatus,
		CacheRevision: row.TokenRevision, ExpiredTime: row.ExpiredTime, RemainQuota: row.RemainQuota,
		UnlimitedQuota: row.UnlimitedQuota, ModelLimitsEnabled: row.ModelLimitsEnabled, ModelLimits: row.ModelLimits,
		AllowIps: row.AllowIps, Group: row.TokenGroup, CrossGroupRetry: row.CrossGroupRetry,
		AutoGroups: row.AutoGroups, SmartRouting: row.SmartRouting}
	return user, token, row.DatabaseNow, nil
}
