package model

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func setGroupGuardOption(t *testing.T, key, value string) {
	t.Helper()
	require.NoError(t, DB.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"value"})}).Create(&Option{Key: key, Value: value}).Error)
}

func TestGroupConfigReadRefreshesMissedRestrictivePolicy(t *testing.T) {
	setupGroupRenameTest(t)
	// A missed Pub/Sub event previously combined the renamed DB identity with
	// the old special policy, losing the premium deny rule entirely.
	require.NoError(t, updateOptionMap("GroupRatio", `{"old":0.25,"premium":2}`))
	require.NoError(t, updateOptionMap("group_ratio_setting.group_special_usable_group", `{"old":{"-:premium":"denied"}}`))
	setGroupGuardOption(t, "GroupRatio", `{"new":0.25,"premium":2}`)
	setGroupGuardOption(t, "group_ratio_setting.group_special_usable_group", `{"new":{"-:premium":"denied"}}`)
	setGroupGuardOption(t, groupConfigVersionOptionKey, "1")
	guard, err := BeginGroupConfigRead(context.Background())
	require.NoError(t, err)
	defer guard.Close()
	assert.Equal(t, int64(1), guard.Version)
	special, ok := ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup.Get("new")
	require.True(t, ok)
	assert.Equal(t, "denied", special["-:premium"])
	assert.False(t, ratio_setting.ContainsGroupRatio("old"))
	assert.Equal(t, 0.25, ratio_setting.GetGroupRatio("new"))
	require.NoError(t, guard.Finish())
}

func TestGroupConfigReadRejectsRemoteCommitAndStaleRouting(t *testing.T) {
	setupGroupRenameTest(t)
	setGroupGuardOption(t, "GroupRatio", `{"old":0.25}`)
	guard, err := BeginGroupConfigRead(context.Background())
	require.NoError(t, err)
	defer guard.Close()
	setGroupGuardOption(t, "GroupRatio", `{"new":0.25}`)
	setGroupGuardOption(t, groupConfigVersionOptionKey, "1")
	require.ErrorIs(t, guard.Finish(), ErrGroupConfigChanged)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/v1/models", nil)
	c.Set(GroupConfigVersionContextKey, int64(0))
	_, err = BeginRequestGroupConfigRead(c)
	require.ErrorIs(t, err, ErrGroupConfigChanged)
	current, err := BeginGroupConfigRead(context.Background())
	require.NoError(t, err)
	require.NoError(t, current.Finish())
	assert.Equal(t, int64(1), groupConfigAppliedVersion.Load())
}

func TestGroupConfigReadWarmOpeningFenceUsesOneQueryAndStillDetectsRemoteCommit(t *testing.T) {
	setupGroupRenameTest(t)
	guard, err := BeginGroupConfigRead(context.Background())
	require.NoError(t, err)
	require.NoError(t, guard.Finish())

	queries := 0
	const hook = "count_warm_group_fence_options"
	require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "options" {
			queries++
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Query().Remove(hook) })
	guard, err = BeginGroupConfigRead(context.Background())
	require.NoError(t, err)
	defer guard.Close()
	require.Equal(t, 1, queries)
	require.Zero(t, guard.Version)

	// A writer on another node can commit without acquiring our process lock.
	setGroupGuardOption(t, groupConfigVersionOptionKey, "1")
	require.ErrorIs(t, guard.Finish(), ErrGroupConfigChanged)
	require.Equal(t, 2, queries)

	guard, err = BeginGroupConfigRead(context.Background())
	require.NoError(t, err)
	defer guard.Close()
	require.EqualValues(t, 1, guard.Version)
	require.NoError(t, guard.Finish())
}

func TestGroupConfigReadCanceledOpeningFenceReleasesRuntimeLock(t *testing.T) {
	setupGroupRenameTest(t)
	guard, err := BeginGroupConfigRead(context.Background())
	require.NoError(t, err)
	require.NoError(t, guard.Finish())

	const hook = "block_opening_group_fence_until_cancel"
	entered := make(chan struct{})
	require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "options" {
			close(entered)
			<-tx.Statement.Context.Done()
			tx.AddError(tx.Statement.Context.Err())
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Query().Remove(hook) })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		guard, err := BeginGroupConfigRead(ctx)
		if guard != nil {
			guard.Close()
		}
		result <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("opening fence did not start")
	}
	writer := make(chan struct{})
	go func() {
		groupConfigRuntimeMutex.Lock()
		defer groupConfigRuntimeMutex.Unlock()
		close(writer)
	}()
	cancel()
	select {
	case err := <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("opening fence did not return")
	}
	select {
	case <-writer:
	case <-time.After(5 * time.Second):
		t.Fatal("canceled opening fence retained the runtime lock")
	}
}

func TestPointGroupConfigFenceChecksPrimaryOnceAndRejectsMissedInvalidation(t *testing.T) {
	setupGroupRenameTest(t)
	current, err := BeginGroupConfigRead(context.Background())
	require.NoError(t, err)
	require.NoError(t, current.Finish())

	queries := 0
	const hook = "count_point_group_fence_options"
	require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "options" {
			queries++
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Query().Remove(hook) })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	require.NoError(t, CheckRequestGroupConfigVersion(nil))
	require.NoError(t, CheckRequestGroupConfigVersion(c))
	require.Zero(t, queries, "internal calls without an ingress fence must remain no-ops")

	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	c.Set(GroupConfigVersionContextKey, "0")
	require.ErrorIs(t, CheckRequestGroupConfigVersion(c), ErrGroupConfigChanged)
	require.Zero(t, queries)

	c.Set(GroupConfigVersionContextKey, current.Version)
	require.NoError(t, CheckRequestGroupConfigVersion(c))
	require.Equal(t, 1, queries)

	// The surrounding read contract still checks both ends for callers that
	// consult actual mutable policy between the two fences.
	guard, err := BeginRequestGroupConfigRead(c)
	require.NoError(t, err)
	require.NoError(t, guard.Finish())
	require.Equal(t, 3, queries)

	setGroupGuardOption(t, groupConfigVersionOptionKey, "1")
	require.ErrorIs(t, CheckRequestGroupConfigVersion(c), ErrGroupConfigChanged)
	require.Equal(t, 4, queries)
	require.Equal(t, current.Version, groupConfigAppliedVersion.Load())

	advanced, err := BeginGroupConfigRead(context.Background())
	require.NoError(t, err)
	require.NoError(t, advanced.Finish())
	c.Set(GroupConfigVersionContextKey, advanced.Version)
	require.NoError(t, CheckRequestGroupConfigVersion(c))
}

func TestGroupConfigReadFailedRefreshIsRetryableAndNeverAcknowledged(t *testing.T) {
	setupGroupRenameTest(t)
	setGroupGuardOption(t, "GroupRatio", `{"new":0.25}`)
	setGroupGuardOption(t, groupConfigVersionOptionKey, "1")
	const callback = "group_guard_injected_plan_failure"
	require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(callback, func(tx *gorm.DB) {
		// Identity reconciliation is a no-op without Redis. Inject the
		// failure into the mandatory full-refresh plan lookup instead.
		if tx.Statement.Table == "subscription_plans" {
			tx.AddError(errors.New("synthetic plan cache failure"))
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Query().Remove(callback) })
	failedRead, err := BeginGroupConfigRead(context.Background())
	if failedRead != nil {
		defer failedRead.Close()
	}
	require.ErrorContains(t, err, "synthetic plan cache failure")
	assert.Equal(t, int64(0), groupConfigAppliedVersion.Load())
	assert.True(t, groupConfigRuntimeInvalid.Load())
	require.NoError(t, DB.Callback().Query().Remove(callback))
	guard, err := BeginGroupConfigRead(context.Background())
	require.NoError(t, err)
	require.NoError(t, guard.Finish())
	assert.Equal(t, int64(1), groupConfigAppliedVersion.Load())
	assert.False(t, groupConfigRuntimeInvalid.Load())
}

func TestGroupConfigReadVersionZeroRejectsAliasConflictAndRecovers(t *testing.T) {
	setupGroupRenameTest(t)
	setGroupGuardOption(t, "GroupRatio", `{"old":1}`)
	setGroupGuardOption(t, "group_ratio_setting.group_ratio", `{"old":9}`)
	loadOptionsFromDatabase()
	assert.True(t, groupConfigRuntimeInvalid.Load())
	_, err := BeginGroupConfigRead(context.Background())
	require.Error(t, err)
	assert.Equal(t, int64(0), groupConfigAppliedVersion.Load())
	setGroupGuardOption(t, "group_ratio_setting.group_ratio", `{"old":1}`)
	guard, err := BeginGroupConfigRead(context.Background())
	require.NoError(t, err)
	require.NoError(t, guard.Finish())
	assert.False(t, groupConfigRuntimeInvalid.Load())
	assert.True(t, groupConfigVersionInitialized.Load())
}

func TestGroupConfigReadWriterCannotExposePartialRuntime(t *testing.T) {
	setupGroupRenameTest(t)
	setGroupGuardOption(t, "GroupRatio", `{"old":0.25}`)
	guard, err := BeginGroupConfigRead(context.Background())
	require.NoError(t, err)
	defer guard.Close()
	setGroupGuardOption(t, "GroupRatio", `{"new":0.25}`)
	setGroupGuardOption(t, groupConfigVersionOptionKey, "1")
	done := make(chan error, 1)
	go func() { done <- applyGroupConfigInvalidation(1, nil, true) }()
	select {
	case err := <-done:
		t.Fatalf("runtime writer crossed active read guard: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	assert.True(t, ratio_setting.ContainsGroupRatio("old"))
	require.ErrorIs(t, guard.Finish(), ErrGroupConfigChanged)
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("runtime writer did not resume after short guard released")
	}
	assert.False(t, ratio_setting.ContainsGroupRatio("old"))
	assert.True(t, ratio_setting.ContainsGroupRatio("new"))
}

func TestGroupConfigVersionFencesTokenWritesInsideNamespaceTransaction(t *testing.T) {
	setupGroupRenameTest(t)
	setGroupGuardOption(t, "GroupRatio", `{"new":0.25,"premium":2}`)
	setGroupGuardOption(t, groupConfigVersionOptionKey, "1")
	user := User{Username: "group-version-owner", Password: "synthetic-hash", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AuthVersion: 1, Group: "new"}
	require.NoError(t, DB.Create(&user).Error)
	ip := "127.0.0.1"
	token := Token{UserId: user.Id, Key: "synthetic-version-test-key", Name: "original", Group: "premium", Status: common.TokenStatusDisabled, RemainQuota: 456, AllowIps: &ip, ExpiredTime: -1}
	require.ErrorIs(t, token.InsertAtGroupConfigVersion(1, 0), ErrGroupConfigChanged)
	var count int64
	require.NoError(t, DB.Model(&Token{}).Where("user_id = ?", user.Id).Count(&count).Error)
	assert.Zero(t, count)
	require.NoError(t, token.InsertAtGroupConfigVersion(1, 1))
	token.Name = "must-not-persist"
	token.RemainQuota = 789
	require.ErrorIs(t, token.UpdateAtGroupConfigVersion(1, 0), ErrGroupConfigChanged)
	var stored Token
	require.NoError(t, DB.First(&stored, token.Id).Error)
	assert.Equal(t, "original", stored.Name)
	assert.Equal(t, 456, stored.RemainQuota)
	assert.Equal(t, common.TokenStatusDisabled, stored.Status)
	assert.Equal(t, "synthetic-version-test-key", stored.Key)
	assert.Equal(t, ip, *stored.AllowIps)
}
