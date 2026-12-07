package model

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type fundedLaneRuntimePGFixture struct {
	r            *FundedLaneRuntimeV1
	admin        *gorm.DB
	cfg          FundedLaneRuntimeConfig
	user         User
	token        Token
	install      func(string, ...string) error
	groupVersion int64
}

// This test owns a randomly named database and roles inside the explicitly
// provided loopback PG18.6 cluster. It never touches the old fixture schemas or
// a fixed port, and tests the production installer without a fixture GUC/name.
func newFundedLaneRuntimePGFixture(t *testing.T, initialGroupVersion ...int64) *fundedLaneRuntimePGFixture {
	t.Helper()
	return newFundedLaneRuntimePGFixtureBeforeInstall(t, nil, initialGroupVersion...)
}

// The optional hook owns its existing ordinary policy/history after writer
// qualification and before funded DDL. Enrollment remains explicit for that
// fixture so upgrade tests can exercise the real operator script.
func newFundedLaneRuntimePGFixtureBeforeInstall(t *testing.T, beforeInstall func(*gorm.DB, User, Token), initialGroupVersion ...int64) *fundedLaneRuntimePGFixture {
	t.Helper()
	require.LessOrEqual(t, len(initialGroupVersion), 1)
	groupVersion := int64(17)
	if len(initialGroupVersion) == 1 {
		groupVersion = initialGroupVersion[0]
	}
	require.GreaterOrEqual(t, groupVersion, int64(0))
	dsn := os.Getenv("TEST_POSTGRES_ADMIN_DSN")
	if dsn == "" || os.Getenv("TEST_FUNDED_POSTGRES_DSN") == "" {
		t.Skip("requires owned loopback funded-lane PostgreSQL18.6 fixture")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, "postgres", u.Scheme)
	require.Equal(t, "/postgres", u.Path)
	require.True(t, net.ParseIP(u.Hostname()).IsLoopback())
	psql := os.Getenv("TEST_FUNDED_PSQL")
	if psql == "" {
		psql = "/workspace/scratch/ed8fe8f9193a/runtime/pg18/usr/lib/postgresql/18/bin/psql"
	}
	require.True(t, filepath.IsAbs(psql))
	open := func(connection string) *gorm.DB {
		db, e := gorm.Open(postgres.New(postgres.Config{DSN: connection, PreferSimpleProtocol: true}), &gorm.Config{Logger: logger.Discard})
		require.NoError(t, e)
		return db
	}
	closeDB := func(db *gorm.DB) { pool, e := db.DB(); require.NoError(t, e); require.NoError(t, pool.Close()) }
	bootstrap := open(dsn)
	t.Cleanup(func() { closeDB(bootstrap) })
	var version, system string
	require.NoError(t, bootstrap.Raw("SHOW server_version_num").Scan(&version).Error)
	require.Equal(t, "180006", version)
	require.NoError(t, bootstrap.Raw("SELECT system_identifier::text FROM pg_control_system()").Scan(&system).Error)
	var random [8]byte
	_, err = rand.Read(random[:])
	require.NoError(t, err)
	suffix := hex.EncodeToString(random[:])
	dbname := "funded_runtime_" + suffix
	runtimeRole := "fl_run_" + suffix
	ownerRole := "fl_owner_" + suffix
	policyRole := "fl_policy_" + suffix
	retiredRole := "fl_old_" + suffix
	for _, v := range []struct {
		name  string
		login string
	}{{runtimeRole, "LOGIN"}, {ownerRole, "NOLOGIN"}, {policyRole, "NOLOGIN"}, {retiredRole, "NOLOGIN"}} {
		require.NoError(t, bootstrap.Exec("CREATE ROLE "+v.name+" "+v.login+" NOSUPERUSER NOINHERIT NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS").Error)
	}
	require.NoError(t, bootstrap.Exec("CREATE DATABASE "+dbname).Error)
	t.Cleanup(func() {
		require.NoError(t, bootstrap.Exec("DROP DATABASE "+dbname+" WITH (FORCE)").Error)
		for _, role := range []string{runtimeRole, policyRole, ownerRole, retiredRole} {
			require.NoError(t, bootstrap.Exec("DROP ROLE "+role).Error)
		}
	})
	u.Path = "/" + dbname
	adminDSN := u.String()
	admin := open(adminDSN)
	require.NoError(t, admin.AutoMigrate(&User{}, &Token{}, &BillingFinalization{}, &BalanceLedgerOperation{}, &BalanceLedger{}, &Option{}, &Channel{}, &BillingProjectionEvent{}, &BillingProjectionApplied{}, &BillingProjectionBucket{}))
	require.NoError(t, admin.AutoMigrate(BonusSourceModels()...))
	for _, statement := range []string{
		"REVOKE ALL ON DATABASE " + dbname + " FROM PUBLIC",
		"REVOKE ALL ON SCHEMA public FROM PUBLIC",
		"GRANT CONNECT ON DATABASE " + dbname + " TO " + runtimeRole,
		"GRANT USAGE ON SCHEMA public TO " + runtimeRole + "," + ownerRole + "," + policyRole,
		"REVOKE EXECUTE ON FUNCTION pg_catalog.pg_control_system() FROM PUBLIC",
		"GRANT EXECUTE ON FUNCTION pg_catalog.pg_control_system() TO " + ownerRole,
		"GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA public TO " + runtimeRole,
		"GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA public TO " + runtimeRole,
	} {
		require.NoError(t, admin.Exec(statement).Error)
	}
	user := User{Id: 730001, Username: "funded-test", Status: common.UserStatusEnabled, Quota: 1000, QuotaPaid: 1000, AuthVersion: 1, CacheRevision: 1, Group: "default"}
	token := Token{Id: 730002, UserId: user.Id, Key: "funded-native-contract-key-000000000000000000000000000000", Status: common.TokenStatusEnabled, RemainQuota: 1000, UsedQuota: 7, CacheRevision: 1, ExpiredTime: -1, Group: "default"}
	require.NoError(t, admin.Create(&user).Error)
	require.NoError(t, admin.Create(&token).Error)
	require.NoError(t, admin.Create(&Channel{Id: 1, Name: "funded-native-test", Key: "provider-test-key"}).Error)
	if groupVersion > 0 {
		require.NoError(t, admin.Create(&Option{Key: groupConfigVersionOptionKey, Value: fmt.Sprint(groupVersion)}).Error)
	}
	var dbOID, loginOID, ownerOID, retiredOID int64
	require.NoError(t, admin.Raw("SELECT oid FROM pg_database WHERE datname=current_database()").Scan(&dbOID).Error)
	for name, target := range map[string]*int64{runtimeRole: &loginOID, ownerRole: &ownerOID, retiredRole: &retiredOID} {
		require.NoError(t, admin.Raw("SELECT oid FROM pg_roles WHERE rolname=?", name).Scan(target).Error)
	}
	digest, err := billingAdmissionRunningExecutableDigest()
	require.NoError(t, err)
	cfg := FundedLaneRuntimeConfig{Version: "funded-lane-v1", SystemIdentifier: system, DatabaseOID: dbOID, LoginOID: loginOID, OwnerOID: ownerOID, Generation: 1, CandidateSHA256: hex.EncodeToString(digest[:]), RetiredLoginOIDs: []int64{retiredOID}}
	upgrade, err := filepath.Abs("../ops/upgrade/lane-runtime-v1")
	require.NoError(t, err)
	install := func(file string, variables ...string) error {
		args := []string{"-Xq", adminDSN, "-v", "ON_ERROR_STOP=1", "-v", "lane_runtime=" + runtimeRole, "-v", "lane_owner=" + ownerRole, "-v", "lane_policy_owner=" + policyRole,
			"-v", "lane_system_identifier=" + system, "-v", fmt.Sprintf("lane_database_oid=%d", dbOID), "-v", "lane_generation=1", "-v", "lane_candidate_sha256=" + cfg.CandidateSHA256,
			"-v", fmt.Sprintf("lane_retired_login_ids=[%d]", retiredOID)}
		for _, variable := range variables {
			args = append(args, "-v", variable)
		}
		args = append(args, "-f", filepath.Join(upgrade, file))
		out, e := exec.Command(psql, args...).CombinedOutput()
		if e != nil {
			return fmt.Errorf("%s: %w: %s", file, e, string(out))
		}
		return nil
	}
	closeDB(admin)
	require.NoError(t, install("00-install-writer-epoch.sql"))
	if beforeInstall != nil {
		func() {
			prepared := open(adminDSN)
			defer closeDB(prepared)
			beforeInstall(prepared, user, token)
		}()
	}
	require.NoError(t, install("01-install.sql"))
	require.Error(t, install("01-install.sql"), "a second installation must refuse without changing the active schema")
	admin = open(adminDSN)
	t.Cleanup(func() { closeDB(admin) })
	if beforeInstall == nil {
		require.NoError(t, admin.Exec("INSERT INTO public.billing_account_admission_policies(user_id,enabled,max_pending,max_reserved_quota,revision) VALUES(?,true,4,200,1)", user.Id).Error)
		require.NoError(t, admin.Exec("INSERT INTO newapi_funded_lane_control_v1.accounts(user_id,enabled,policy_revision,max_pending,max_reserved_quota) VALUES(?,true,1,4,200)", user.Id).Error)
	}
	u.User = url.User(runtimeRole)
	runtimeDSN := u.String()
	oldDB := DB
	main := open(runtimeDSN)
	requests := open(runtimeDSN)
	maintenance := open(runtimeDSN)
	DB = main
	t.Cleanup(func() { DB = oldDB; closeDB(maintenance); closeDB(requests); closeDB(main) })
	for db, max := range map[*gorm.DB]int{main: 4, requests: 16, maintenance: 2} {
		pool, e := db.DB()
		require.NoError(t, e)
		pool.SetMaxOpenConns(max)
		pool.SetMaxIdleConns(max)
	}
	r, err := NewFundedLaneRuntimeV1(context.Background(), requests, cfg)
	require.NoError(t, err)
	require.NoError(t, r.ConfigureMaintenancePool(context.Background(), maintenance))
	return &fundedLaneRuntimePGFixture{r: r, admin: admin, cfg: cfg, user: user, token: token, install: install, groupVersion: groupVersion}
}

func (f *fundedLaneRuntimePGFixture) grant(lane string) PaidLaneV1GrantRef {
	return PaidLaneV1GrantRef{LaneID: lane, Epoch: 1, Generation: 1, UserID: f.user.Id, TokenID: f.token.Id, TokenFingerprint: BillingTokenFingerprint(f.token.Key), TokenRevision: 1, UserAuthVersion: 1, UserRevision: 1}
}
func (f *fundedLaneRuntimePGFixture) owner(t *testing.T, grant PaidLaneV1GrantRef, id string) (PaidLaneV1OwnerRef, []byte, []byte) {
	t.Helper()
	body := []byte(`{"model":"native-test","messages":[{"role":"user","content":"hello"}],"max_tokens":10}`)
	q := paidlanequote.Quote{Version: 2, Model: "native-test", Group: "default", GroupConfigVersion: f.groupVersion, ChannelID: 1, ModelRatio: 1, CompletionRatio: 1, GroupRatio: 1, OutputLimit: 10, InputLimit: 40, ProviderContractDigest: strings.Repeat("a", 64), OutboundDigest: sha256.Sum256(body)}
	quote, digest, err := paidlanequote.Canonical(q)
	require.NoError(t, err)
	ref := PaidLaneV1OwnerRef{RequestID: id, LaneID: grant.LaneID, Epoch: grant.Epoch, Generation: grant.Generation, UserID: grant.UserID, TokenID: grant.TokenID, TokenFingerprint: grant.TokenFingerprint, TokenRevision: grant.TokenRevision, UserAuthVersion: grant.UserAuthVersion, UserRevision: grant.UserRevision, QuoteDigest: digest, Reserved: 50}
	return ref, quote, body
}

func TestFundedLaneRuntimePostgresBaselineGroupVersion(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	ctx := context.Background()
	r := f.r
	version, err := readGroupConfigVersion(ctx)
	require.NoError(t, err)
	require.Zero(t, version)
	var optionCount int64
	require.NoError(t, f.admin.Model(&Option{}).Where("key=?", groupConfigVersionOptionKey).Count(&optionCount).Error)
	require.Zero(t, optionCount, "exercise a genuine fresh installation with no synthesized version row")
	require.ErrorIs(t, f.admin.Transaction(func(tx *gorm.DB) error {
		_, err := lockBillingLaneV1GroupAuthorityTx(tx)
		return err
	}), ErrGroupConfigChanged, "the original sealed v1 fixture still requires a positive version")
	grant := f.grant("runtime-baseline")
	lease := time.Now().Unix() + 600
	_, err = r.FundGrant(ctx, grant, "allocation-baseline", 100, lease, FundedLaneV1GrantLimits{MaxPending: 2, MaxReservedQuota: 100})
	require.NoError(t, err)
	// First insertion and key renaming must obey the same namespace fence as
	// updates; an absent option must not let a live grant change authority.
	require.Error(t, f.admin.Create(&Option{Key: groupConfigVersionOptionKey, Value: "1"}).Error)
	require.NoError(t, f.admin.Create(&Option{Key: "unrelated-baseline-option", Value: "1"}).Error)
	require.Error(t, f.admin.Model(&Option{}).Where("key=?", "unrelated-baseline-option").Update("key", groupConfigVersionOptionKey).Error)
	ref, quote, body := f.owner(t, grant, "runtime-baseline-owner")
	wrongQuote, err := paidlanequote.Decode(quote)
	require.NoError(t, err)
	wrongQuote.GroupConfigVersion = 1
	wrongRaw, wrongDigest, err := paidlanequote.Canonical(wrongQuote)
	require.NoError(t, err)
	wrongRef := ref
	wrongRef.RequestID, wrongRef.QuoteDigest = "runtime-baseline-wrong-version", wrongDigest
	_, err = r.Reserve(ctx, wrongRef, wrongRaw, "127.0.0.1")
	require.Error(t, err)
	var ownerCount int64
	require.NoError(t, f.admin.Table("public.billing_finalizations").Where("request_id=?", wrongRef.RequestID).Count(&ownerCount).Error)
	require.Zero(t, ownerCount)
	before, err := r.SnapshotGrant(ctx, grant)
	require.NoError(t, err)
	require.Equal(t, 100, before.PaidAvailable)
	require.Zero(t, before.Held)
	_, err = r.Reserve(ctx, ref, quote, "127.0.0.1")
	require.NoError(t, err)
	_, attempt, err := r.PrepareFencedDispatch(ctx, ref, sha256.Sum256(body), "127.0.0.1")
	require.NoError(t, err)
	require.NoError(t, attempt.Send(ctx, body, func(context.Context, []byte) error { return nil }))
	proof := PaidLaneV1TerminalUsageProof{OutboundDigest: sha256.Sum256(body), TerminalResponseDigest: sha256.Sum256([]byte("baseline native terminal SSE usage + DONE")), PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, NativeStream: true}
	_, _, err = r.Observe(ctx, ref, proof)
	require.NoError(t, err)
	settled, err := r.Settle(ctx, ref)
	require.NoError(t, err)
	require.Equal(t, 15, settled.Actual)
	require.Error(t, f.admin.Create(&Option{Key: groupConfigVersionOptionKey, Value: "1"}).Error)
	_, err = r.StopGrant(ctx, grant)
	require.NoError(t, err)
	closed, err := r.CloseGrant(ctx, grant, "return-baseline", "allocation-baseline")
	require.NoError(t, err)
	require.Equal(t, 85, closed.ReturnedQuota)
	require.NoError(t, f.admin.Create(&Option{Key: groupConfigVersionOptionKey, Value: "1"}).Error)
	settled, err = r.RecoverSettlement(ctx, ref)
	require.NoError(t, err)
	require.True(t, settled.Replayed, "historical settlement keeps its original zero-version identity")
	next := grant
	next.Epoch++
	next.Generation++
	_, err = r.FundGrant(ctx, next, "allocation-baseline-next", 100, lease, FundedLaneV1GrantLimits{MaxPending: 2, MaxReservedQuota: 100})
	require.NoError(t, err)
	staleRef, staleQuote, _ := f.owner(t, next, "runtime-stale-baseline")
	_, err = r.Reserve(ctx, staleRef, staleQuote, "127.0.0.1")
	require.Error(t, err)
	require.NoError(t, f.admin.Table("public.billing_finalizations").Where("request_id=?", staleRef.RequestID).Count(&ownerCount).Error)
	require.Zero(t, ownerCount)
	f.groupVersion = 1
	currentRef, currentQuote, _ := f.owner(t, next, "runtime-current-group-version")
	_, err = r.Reserve(ctx, currentRef, currentQuote, "127.0.0.1")
	require.NoError(t, err)
	_, err = r.CancelBeforeDispatch(ctx, currentRef)
	require.NoError(t, err)
}

func TestFundedLaneRuntimePostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t)
	ctx := context.Background()
	r := f.r
	first, second := f.grant("runtime-a"), f.grant("runtime-b")
	lease := time.Now().Add(time.Hour).Unix()
	limits := FundedLaneV1GrantLimits{MaxPending: 2, MaxReservedQuota: 100}
	for _, g := range []PaidLaneV1GrantRef{first, second} {
		receipt, err := r.FundGrant(ctx, g, "allocation-"+g.LaneID, 100, lease, limits)
		require.NoError(t, err)
		require.True(t, receipt.Committed)
		require.Equal(t, 100, receipt.PaidAvailable)
	}
	require.ErrorIs(t, CheckUnsupportedBillingLaneState(f.admin), ErrUnsupportedBillingLaneState)
	require.ErrorIs(t, CheckUnsupportedBillingLaneState(DB), ErrUnsupportedBillingLaneState)
	require.ErrorIs(t, checkUnsupportedBillingLaneState(DB, &FundedLaneRuntimeV1{}), ErrUnsupportedBillingLaneState)
	require.ErrorIs(t, checkUnsupportedBillingLaneState(f.admin, r), ErrUnsupportedBillingLaneState)
	require.NoError(t, checkUnsupportedBillingLaneState(DB, r))
	readOnly := DB.Begin(&sql.TxOptions{ReadOnly: true})
	require.NoError(t, readOnly.Error)
	require.NoError(t, checkUnsupportedBillingLaneState(readOnly, r))
	require.NoError(t, readOnly.Rollback().Error)
	require.NoError(t, f.admin.Exec("CREATE TABLE public.billing_lane_unreviewed_v9(id integer)").Error)
	require.NoError(t, f.admin.Exec("INSERT INTO public.billing_lane_unreviewed_v9 VALUES(1)").Error)
	var runtimeName string
	require.NoError(t, DB.Raw("SELECT current_user").Scan(&runtimeName).Error)
	require.NoError(t, f.admin.Exec("GRANT SELECT ON public.billing_lane_unreviewed_v9 TO "+runtimeName).Error)
	require.ErrorIs(t, checkUnsupportedBillingLaneState(DB, r), ErrUnsupportedBillingLaneState)
	require.NoError(t, f.admin.Exec("DROP TABLE public.billing_lane_unreviewed_v9").Error)
	var user User
	var token Token
	require.NoError(t, f.admin.First(&user, f.user.Id).Error)
	require.NoError(t, f.admin.First(&token, f.token.Id).Error)
	require.Equal(t, 800, user.QuotaPaid)
	require.Equal(t, 800, token.RemainQuota)
	require.Equal(t, int64(1), user.CacheRevision)
	require.Equal(t, int64(1), token.CacheRevision)
	replayed, err := r.FundGrant(ctx, first, "allocation-runtime-a", 100, lease, limits)
	require.NoError(t, err)
	require.True(t, replayed.Replayed)
	_, err = r.FundGrant(ctx, f.grant("too-many"), "allocation-too-many", 10, lease, FundedLaneV1GrantLimits{MaxPending: 1, MaxReservedQuota: 10})
	require.Error(t, err)
	grants, err := r.ActiveGrants(ctx, user.Id, token.Id, BillingTokenFingerprint(token.Key))
	require.NoError(t, err)
	require.Len(t, grants, 2)
	enrollment, err := r.Enrollment(ctx, user.Id)
	require.NoError(t, err)
	require.True(t, enrollment.Enabled)
	require.Equal(t, 4, enrollment.MaxPending)
	ref, quote, body := f.owner(t, first, "runtime-request-settle")
	underfunded := ref
	underfunded.RequestID = "runtime-underfunded"
	underfunded.Reserved = 1
	_, err = r.Reserve(ctx, underfunded, quote, "127.0.0.1")
	require.ErrorIs(t, err, ErrFundedLaneV1Capacity)
	var underfundedCount int64
	require.NoError(t, f.admin.Table("public.billing_finalizations").Where("request_id=?", underfunded.RequestID).Count(&underfundedCount).Error)
	require.Zero(t, underfundedCount)
	before, err := r.SnapshotGrant(ctx, first)
	require.NoError(t, err)
	require.Equal(t, 100, before.PaidAvailable)
	require.Zero(t, before.Held)
	// Hold BOTH root financial rows. All request stages must still commit using
	// only the original owner/grant/control and immutable analytical event.
	rootLock := f.admin.Begin()
	require.NoError(t, rootLock.Error)
	require.NoError(t, rootLock.Exec("SELECT id FROM public.users WHERE id=? FOR UPDATE", user.Id).Error)
	require.NoError(t, rootLock.Exec("SELECT id FROM public.tokens WHERE id=? FOR UPDATE", token.Id).Error)
	deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	bounded, locks := WithBillingRequestLockObservation(deadline)
	reserved, err := r.Reserve(bounded, ref, quote, "127.0.0.1")
	require.NoError(t, err)
	require.True(t, reserved.Committed)
	_, attempt, err := r.PrepareFencedDispatch(bounded, ref, sha256.Sum256(body), "127.0.0.1")
	require.NoError(t, err)
	var streamContext context.Context
	require.NoError(t, attempt.Send(bounded, body, func(c context.Context, b []byte) error { streamContext = c; require.Equal(t, body, b); return nil }))
	require.NoError(t, streamContext.Err(), "header transaction cleanup must not cancel the SSE context")
	require.Error(t, attempt.Send(bounded, body, func(context.Context, []byte) error { t.Fatal("attempt sent twice"); return nil }))
	proof := PaidLaneV1TerminalUsageProof{OutboundDigest: sha256.Sum256(body), TerminalResponseDigest: sha256.Sum256([]byte("native terminal SSE usage + DONE")), PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, NativeStream: true}
	observed, _, err := r.Observe(bounded, ref, proof)
	require.NoError(t, err)
	require.Equal(t, "lane_observed_v1", observed.State)
	settled, err := r.Settle(bounded, ref)
	require.NoError(t, err)
	require.Equal(t, 15, settled.Actual)
	require.True(t, settled.Committed)
	walletLocks, tokenLocks := locks.Counts()
	require.Zero(t, walletLocks)
	require.Zero(t, tokenLocks)
	require.NoError(t, rootLock.Rollback().Error)
	settled, err = r.RecoverSettlement(ctx, ref)
	require.NoError(t, err)
	require.True(t, settled.Replayed)
	lookup, err := r.Lookup(ctx, ref)
	require.NoError(t, err)
	require.Equal(t, "lane_settled_v1", lookup.State)
	var outbox []BillingProjectionEvent
	require.NoError(t, f.admin.Where("request_id=?", ref.RequestID).Find(&outbox).Error)
	require.Len(t, outbox, 1)
	require.Equal(t, billingLaneV1Source, outbox[0].Source)
	var logJobs int64
	require.NoError(t, f.admin.Table(fundedLaneLogTable).Where("request_id=?", ref.RequestID).Count(&logJobs).Error)
	require.EqualValues(t, 1, logJobs)
	projected, err := ProjectBillingBatch(ctx, r.maintenance.main, 32)
	require.NoError(t, err)
	require.Equal(t, 1, projected)
	projected, err = ProjectBillingBatch(ctx, r.maintenance.main, 32)
	require.NoError(t, err)
	require.Zero(t, projected)
	count, err := r.ProjectStatistics(ctx, 32)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	count, err = r.ProjectStatistics(ctx, 32)
	require.NoError(t, err)
	require.Zero(t, count)
	require.NoError(t, f.admin.First(&user, user.Id).Error)
	require.NoError(t, f.admin.First(&token, token.Id).Error)
	require.Equal(t, 15, user.UsedQuota)
	require.Equal(t, 1, user.RequestCount)
	require.Equal(t, 22, token.UsedQuota)
	// Definitively un-dispatched cancellation retains a receipt; duplicate
	// cancellation cannot add another unit to the available budget.
	cancelRef, cancelQuote, _ := f.owner(t, first, "runtime-request-cancel")
	_, err = r.Reserve(ctx, cancelRef, cancelQuote, "127.0.0.1")
	require.NoError(t, err)
	cancelled, err := r.CancelBeforeDispatch(ctx, cancelRef)
	require.NoError(t, err)
	require.True(t, cancelled.Committed)
	cancelled, err = r.CancelBeforeDispatch(ctx, cancelRef)
	require.NoError(t, err)
	require.True(t, cancelled.Replayed)
	for _, g := range []PaidLaneV1GrantRef{first, second} {
		_, err = r.StopGrant(ctx, g)
		require.NoError(t, err)
		closed, e := r.CloseGrant(ctx, g, "return-"+g.LaneID, "allocation-"+g.LaneID)
		require.NoError(t, e)
		require.True(t, closed.Committed)
		again, e := r.CloseGrant(ctx, g, "return-"+g.LaneID, "allocation-"+g.LaneID)
		require.NoError(t, e)
		require.True(t, again.Replayed)
	}
	require.NoError(t, f.admin.First(&user, user.Id).Error)
	require.NoError(t, f.admin.First(&token, token.Id).Error)
	require.Equal(t, 985, user.QuotaPaid)
	require.Equal(t, 985, token.RemainQuota)
	// A cancellation-only grant returns its whole budget, while a fully spent
	// grant writes a durable zero-return receipt. The latter closes before its
	// statistics worker, then replays after used_quota has advanced.
	zeroSpend := f.grant("runtime-cancel-only")
	_, err = r.FundGrant(ctx, zeroSpend, "allocation-cancel-only", 100, lease, limits)
	require.NoError(t, err)
	zeroRef, zeroQuote, _ := f.owner(t, zeroSpend, "runtime-cancel-only-owner")
	_, err = r.Reserve(ctx, zeroRef, zeroQuote, "127.0.0.1")
	require.NoError(t, err)
	_, err = r.CancelBeforeDispatch(ctx, zeroRef)
	require.NoError(t, err)
	_, err = r.StopGrant(ctx, zeroSpend)
	require.NoError(t, err)
	zeroClosed, err := r.CloseGrant(ctx, zeroSpend, "return-cancel-only", "allocation-cancel-only")
	require.NoError(t, err)
	require.Equal(t, 100, zeroClosed.ReturnedQuota)
	require.Zero(t, zeroClosed.SpentQuota)
	fullySpent := f.grant("runtime-fully-spent")
	_, err = r.FundGrant(ctx, fullySpent, "allocation-fully-spent", 50, lease, FundedLaneV1GrantLimits{MaxPending: 1, MaxReservedQuota: 50})
	require.NoError(t, err)
	spentRef, spentQuote, spentBody := f.owner(t, fullySpent, "runtime-fully-spent-owner")
	_, err = r.Reserve(ctx, spentRef, spentQuote, "127.0.0.1")
	require.NoError(t, err)
	_, attempt, err = r.PrepareFencedDispatch(ctx, spentRef, sha256.Sum256(spentBody), "127.0.0.1")
	require.NoError(t, err)
	require.NoError(t, attempt.Send(ctx, spentBody, func(context.Context, []byte) error { return nil }))
	fullProof := proof
	fullProof.PromptTokens = 40
	fullProof.CompletionTokens = 10
	fullProof.TotalTokens = 50
	_, _, err = r.Observe(ctx, spentRef, fullProof)
	require.NoError(t, err)
	_, err = r.Settle(ctx, spentRef)
	require.NoError(t, err)
	_, err = r.StopGrant(ctx, fullySpent)
	require.NoError(t, err)
	zeroReturn, err := r.CloseGrant(ctx, fullySpent, "return-fully-spent", "allocation-fully-spent")
	require.NoError(t, err)
	require.Zero(t, zeroReturn.ReturnedQuota)
	require.Equal(t, 50, zeroReturn.SpentQuota)
	// Backlogged statistics must not delay a safety disable of the original
	// Key. Keep its revision here so the later separate review scenario can use
	// the same original credential after the deliberate test re-enable.
	require.NoError(t, f.admin.Model(&Token{}).Where("id=?", token.Id).Update("status", common.TokenStatusDisabled).Error)
	count, err = r.ProjectStatistics(ctx, 32)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	againClosed, err := r.CloseGrant(ctx, fullySpent, "return-fully-spent", "allocation-fully-spent")
	require.NoError(t, err)
	require.True(t, againClosed.Replayed)
	require.NoError(t, f.admin.First(&user, user.Id).Error)
	require.NoError(t, f.admin.First(&token, token.Id).Error)
	require.Equal(t, 935, user.QuotaPaid)
	require.Equal(t, 935, token.RemainQuota)
	require.Equal(t, 65, user.UsedQuota)
	require.Equal(t, 72, token.UsedQuota)
	require.NoError(t, f.admin.Model(&Token{}).Where("id=?", token.Id).Update("status", common.TokenStatusEnabled).Error)
	// Rotating the exact lane retains its monotonic original credential fence.
	next := first
	next.Epoch++
	next.Generation++
	_, err = r.FundGrant(ctx, next, "allocation-runtime-a-2", 100, lease, limits)
	require.NoError(t, err)
	reviewRef, reviewQuote, reviewBody := f.owner(t, next, "runtime-request-review")
	_, err = r.Reserve(ctx, reviewRef, reviewQuote, "127.0.0.1")
	require.NoError(t, err)
	_, attempt, err = r.PrepareFencedDispatch(ctx, reviewRef, sha256.Sum256(reviewBody), "127.0.0.1")
	require.NoError(t, err)
	require.NoError(t, attempt.Send(ctx, reviewBody, func(context.Context, []byte) error { return nil }))
	proof.OutboundDigest = sha256.Sum256(reviewBody)
	proof.PromptTokens = 41
	proof.CompletionTokens = 0
	proof.TotalTokens = 41
	observed, _, err = r.Observe(ctx, reviewRef, proof)
	require.NoError(t, err)
	require.Equal(t, "lane_review_v1", observed.State, "provider input bound must retain hold even when total charge is within reserve")
	_, err = r.RecoverSettlement(ctx, reviewRef)
	require.Error(t, err)
	_, err = r.CancelBeforeDispatch(ctx, reviewRef)
	require.Error(t, err)
	require.NoError(t, f.admin.Model(&Token{}).Where("id=?", token.Id).Updates(map[string]any{"status": common.TokenStatusDisabled, "cache_revision": 2}).Error)
	snapshot, err := r.SnapshotGrant(ctx, next)
	require.NoError(t, err)
	require.Equal(t, "stopped", snapshot.Phase)
	require.Equal(t, 50, snapshot.Held)
	_, err = r.CloseGrant(ctx, next, "return-review", "allocation-runtime-a-2")
	require.Error(t, err)
	pending, err := r.RecoveryOwners(ctx, "", 100)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	require.Equal(t, reviewRef, pending[0].Owner)
	// Runtime cannot edit its authorization or account caps, and an ordinary
	// request cannot acquire a second owner for this enrolled account.
	require.Error(t, r.main.Exec("UPDATE newapi_funded_lane_control_v1.installation SET phase='stopped'").Error)
	require.Error(t, r.main.Exec("UPDATE newapi_funded_lane_control_v1.accounts SET max_pending=4096").Error)
	require.Error(t, f.admin.Model(&User{}).Where("id=?", user.Id).Update("quota", gorm.Expr("quota+1")).Error)
	require.Equal(t, 16, r.PoolStats().Requests.MaxOpenConnections)
	require.Equal(t, 2, r.PoolStats().Maintenance.MaxOpenConnections)
}
