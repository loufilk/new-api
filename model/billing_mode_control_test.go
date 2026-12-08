package model

import (
	"context"
	"net"
	"net/url"
	"os"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func billingModeControlDatabase(t *testing.T) *gorm.DB {
	t.Helper()
	raw := os.Getenv("TEST_POSTGRES_DSN")
	if raw == "" {
		t.Skip("requires owned loopback PostgreSQL TEST_POSTGRES_DSN")
	}
	dsn, err := url.Parse(raw)
	require.NoError(t, err)
	require.True(t, net.ParseIP(dsn.Hostname()).IsLoopback())
	schema := "billing_control_" + common.GetUUID()
	query := dsn.Query()
	query.Set("search_path", schema)
	dsn.RawQuery = query.Encode()
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn.String(), PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.Exec("CREATE SCHEMA "+schema).Error)
	require.NoError(t, db.AutoMigrate(&Option{}, &SystemTask{}, &SystemSyncTopic{}, &SystemInstance{}))
	oldDB, oldControl, oldRuntime, oldConfig := DB, billingModeControl.Load(), billingModeRuntime.Load(), common.SpeedBillingConfigSnapshot()
	DB = db
	billingModeControl.Store(nil)
	billingModeRuntime.Store(nil)
	cfg := common.DefaultSpeedBillingConfig()
	cfg.Enabled, cfg.HotSwitchEnabled = false, true
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	SetBillingModeRuntimeCapabilities("combined", true, true)
	SetBillingModeRuntimeReady(true, "")
	require.NoError(t, ReloadBillingModeControl(t.Context()))
	t.Cleanup(func() {
		DB = oldDB
		billingModeControl.Store(oldControl)
		billingModeRuntime.Store(oldRuntime)
		require.NoError(t, common.SetSpeedBillingConfig(oldConfig))
		require.NoError(t, db.Exec("DROP SCHEMA "+schema+" CASCADE").Error)
		require.NoError(t, pool.Close())
	})
	seedBillingModeAcknowledgment(t, "combined", BillingModeRuntimeStatus())
	return db
}

func seedBillingModeAcknowledgment(t *testing.T, name string, ack BillingModeNodeAcknowledgment) {
	t.Helper()
	info := map[string]any{"sync": map[string]any{SyncTopicBillingMode: map[string]any{
		"applied_at": common.GetTimestamp(), "billing_mode": ack,
	}}}
	require.NoError(t, UpsertSystemInstance(name, info, common.GetTimestamp(), common.GetTimestamp()))
}

func TestBillingModeControlPostgresConcurrentCASAndReload(t *testing.T) {
	db := billingModeControlDatabase(t)
	start := make(chan struct{})
	results := make(chan error, 2)
	var workers sync.WaitGroup
	for range 2 {
		workers.Go(func() {
			<-start
			_, err := UpdateBillingModeControl(t.Context(), common.BillingModeSpeedFirst, 0, 7)
			results <- err
		})
	}
	close(start)
	workers.Wait()
	close(results)
	var succeeded, conflicted int
	for err := range results {
		if err == nil {
			succeeded++
		} else {
			require.ErrorIs(t, err, ErrBillingModeRevisionConflict)
			conflicted++
		}
	}
	assert.Equal(t, 1, succeeded)
	assert.Equal(t, 1, conflicted)
	control, err := GetBillingModeControl(t.Context())
	require.NoError(t, err)
	assert.Equal(t, common.BillingModeSpeedFirst, control.TargetMode)
	assert.EqualValues(t, 1, control.Revision)
	assert.Equal(t, 7, control.UpdatedBy)
	var count int64
	require.NoError(t, db.Model(&SystemTask{}).Where("type = ?", SyncTaskType(SyncTopicBillingMode)).Count(&count).Error)
	assert.EqualValues(t, 1, count)
	assert.Equal(t, common.BillingModeStrict, BillingModeControlSnapshot().TargetMode, "a committed target is not a node acknowledgment")
	require.NoError(t, ReloadBillingModeControl(t.Context()))
	assert.Equal(t, control, BillingModeControlSnapshot())
	_, ready, err := GetBillingModeNodes(t.Context(), control)
	require.NoError(t, err)
	assert.False(t, ready, "the earlier heartbeat cannot acknowledge the new target")
	seedBillingModeAcknowledgment(t, "combined", BillingModeRuntimeStatus())
	_, ready, err = GetBillingModeNodes(t.Context(), control)
	require.NoError(t, err)
	assert.True(t, ready)
	next, err := UpdateBillingModeControl(t.Context(), common.BillingModeStrict, 1, 8)
	require.NoError(t, err)
	assert.EqualValues(t, 2, next.Revision)
	// Simulate a fresh node: the durable target, not its old env default, wins.
	billingModeControl.Store(nil)
	require.NoError(t, ReloadBillingModeControl(t.Context()))
	assert.Equal(t, next, BillingModeControlSnapshot())
}

func TestBillingModeControlPostgresNotificationFailureRollsBackTarget(t *testing.T) {
	db := billingModeControlDatabase(t)
	require.NoError(t, db.Exec(`CREATE FUNCTION fail_billing_mode_notification() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected sync storage failure'; END $$`).Error)
	require.NoError(t, db.Exec(`CREATE TRIGGER fail_billing_mode_notification BEFORE INSERT ON system_tasks FOR EACH ROW EXECUTE FUNCTION fail_billing_mode_notification()`).Error)
	_, err := UpdateBillingModeControl(t.Context(), common.BillingModeSpeedFirst, 0, 7)
	require.Error(t, err)
	control, err := GetBillingModeControl(t.Context())
	require.NoError(t, err)
	assert.EqualValues(t, 0, control.Revision)
	assert.Equal(t, common.BillingModeStrict, control.TargetMode)
	var count int64
	require.NoError(t, db.Model(&Option{}).Where(&Option{Key: BillingModeControlOptionKey}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestBillingModeControlPostgresMissingCapabilityAndMissingWorkerBlockChanges(t *testing.T) {
	db := billingModeControlDatabase(t)
	legacy := map[string]any{"sync": map[string]any{SyncTopicOptions: map[string]any{"revision": 99, "applied_at": common.GetTimestamp()}}}
	require.NoError(t, UpsertSystemInstance("old-gateway", legacy, common.GetTimestamp(), common.GetTimestamp()))
	_, err := UpdateBillingModeControl(t.Context(), common.BillingModeSpeedFirst, 0, 7)
	require.ErrorIs(t, err, ErrBillingModeClusterNotReady)
	require.NoError(t, db.Model(&SystemInstance{}).Where("node_name = ?", "old-gateway").Update("last_seen_at", common.GetTimestamp()-SystemInstanceStaleAfterSeconds-1).Error)
	_, err = UpdateBillingModeControl(t.Context(), common.BillingModeSpeedFirst, 0, 7)
	require.ErrorIs(t, err, ErrBillingModeClusterNotReady, "heartbeat expiry is not evidence that an old gateway has exited")
	require.NoError(t, db.Where("node_name = ?", "old-gateway").Delete(&SystemInstance{}).Error)
	ack := BillingModeRuntimeStatus()
	ack.ProcessRole, ack.GatewayIngress, ack.SettlementWorker = "admin", false, false
	seedBillingModeAcknowledgment(t, "combined", ack)
	_, err = UpdateBillingModeControl(t.Context(), common.BillingModeSpeedFirst, 0, 7)
	require.ErrorIs(t, err, ErrBillingModeClusterNotReady, "an admin-only acknowledgment is not a serving cluster")
	ack.ProcessRole, ack.GatewayIngress = "gateway", true
	seedBillingModeAcknowledgment(t, "combined", ack)
	_, err = UpdateBillingModeControl(t.Context(), common.BillingModeSpeedFirst, 0, 7)
	require.ErrorIs(t, err, ErrBillingModeClusterNotReady, "gateways require an acknowledged settlement worker")
}

func TestBillingModeControlRejectsGenericWritesAndCorruptReload(t *testing.T) {
	db := billingModeControlDatabase(t)
	require.Error(t, UpdateOption(BillingModeControlOptionKey, `{"target_mode":"speed_first"}`))
	require.Error(t, UpdateOptionsBulk(map[string]string{BillingModeControlOptionKey: "strict"}))
	require.NoError(t, db.Create(&Option{Key: BillingModeControlOptionKey, Value: `{"target_mode":"speed_first","revision":-1}`}).Error)
	before := BillingModeControlSnapshot()
	require.ErrorIs(t, ReloadBillingModeControl(context.Background()), ErrBillingModeControlInvalid)
	assert.Equal(t, before, BillingModeControlSnapshot(), "a malformed stored value never replaces the last valid target")
}
