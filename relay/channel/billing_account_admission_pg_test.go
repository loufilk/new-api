package channel

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	walletmodule "github.com/QuantumNous/new-api/modules/chuanapi/wallet"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// This fixture is opt-in and process-scoped because activation deliberately has
// no production reset API. Run this exact test alone in an owned fresh PG18.6
// namespace. It creates a random dedicated database and noninheriting roles;
// all financial requests run as the restricted runtime, never as bootstrap.
func newBillingAdmissionPGFixture(t *testing.T) (*gorm.DB, map[string]any) {
	t.Helper()
	dsn := os.Getenv("TEST_ACCOUNT_ADMISSION_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires explicit owned PG18.6 account-admission fixture")
	}
	require.Equal(t, "1", os.Getenv("ACCOUNT_ADMISSION_FIXTURE_OWNED"))
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, "postgres", parsed.Scheme)
	require.Equal(t, "/postgres", parsed.Path)
	require.True(t, net.ParseIP(parsed.Hostname()).IsLoopback())
	bootstrap, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	bootstrapPool, err := bootstrap.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, bootstrapPool.Close()) })
	var version, systemID string
	require.NoError(t, bootstrap.Raw("SHOW server_version_num").Scan(&version).Error)
	require.Equal(t, "180006", version)
	require.NoError(t, bootstrap.Raw("SELECT system_identifier::text FROM pg_catalog.pg_control_system()").Scan(&systemID).Error)
	var nonce [12]byte
	_, err = rand.Read(nonce[:])
	require.NoError(t, err)
	suffix := hex.EncodeToString(nonce[:])
	database := "newapi_admission_qa_" + suffix
	runtimeRole, controlRole, policyRole, retiredRole, ownerRole := "aa_runtime_"+suffix, "aa_control_"+suffix, "aa_policy_"+suffix, "aa_retired_"+suffix, "aa_owner_"+suffix
	for _, role := range []string{ownerRole, controlRole, policyRole, retiredRole, runtimeRole} {
		login := "NOLOGIN"
		if role == runtimeRole {
			login = "LOGIN"
		}
		require.NoError(t, bootstrap.Exec("CREATE ROLE "+role+" "+login+" NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION").Error)
	}
	require.NoError(t, bootstrap.Exec("CREATE DATABASE "+database+" OWNER "+ownerRole).Error)
	t.Cleanup(func() {
		require.NoError(t, bootstrap.Exec("DROP DATABASE "+database+" WITH (FORCE)").Error)
		for _, role := range []string{runtimeRole, controlRole, policyRole, retiredRole, ownerRole} {
			require.NoError(t, bootstrap.Exec("DROP ROLE "+role).Error)
		}
	})
	parsed.Path = "/" + database
	admin, err := gorm.Open(postgres.New(postgres.Config{DSN: parsed.String(), PreferSimpleProtocol: true}), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	adminPool, err := admin.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, adminPool.Close()) })
	models := []any{&model.Option{}, &model.User{}, &model.Token{}, &model.Channel{}, &model.Ability{}, &model.Log{},
		&model.BillingFinalization{}, &model.BalanceLedger{}, &model.BalanceLedgerOperation{}, &model.Model{}, &model.Vendor{},
		&model.ModelBonusEligibleAudit{}, &model.ReferralCommission{}, &model.SubscriptionPlan{}, &model.UserSubscription{}, &model.SubscriptionPreConsumeRecord{}}
	models = append(models, model.BonusSourceModels()...)
	models = append(models, model.ReferralRewardModels()...)
	require.NoError(t, admin.AutoMigrate(models...))
	for _, statement := range []string{
		"REVOKE ALL ON DATABASE " + database + " FROM PUBLIC",
		"REVOKE ALL ON SCHEMA public FROM PUBLIC",
		"GRANT CONNECT ON DATABASE " + database + " TO " + runtimeRole,
		"GRANT USAGE ON SCHEMA public TO " + runtimeRole,
		"GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA public TO " + runtimeRole,
		"GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA public TO " + runtimeRole,
		`CREATE TABLE public.billing_account_admission_policies (user_id bigint PRIMARY KEY,enabled boolean NOT NULL,max_pending integer NOT NULL,max_reserved_quota bigint NOT NULL,revision bigint NOT NULL)`,
		"ALTER TABLE public.billing_account_admission_policies OWNER TO " + policyRole,
		"GRANT SELECT ON public.billing_account_admission_policies TO " + runtimeRole,
		`CREATE INDEX idx_billing_finalizations_admission_open_user_req ON public.billing_finalizations(user_id) WHERE state COLLATE pg_catalog."C" IS DISTINCT FROM 'settled' AND state COLLATE pg_catalog."C" IS DISTINCT FROM 'refunded'`,
		"CREATE SCHEMA newapi_account_admission_control_v1 AUTHORIZATION " + controlRole,
		"GRANT USAGE ON SCHEMA newapi_account_admission_control_v1 TO " + runtimeRole,
		`CREATE TABLE newapi_account_admission_control_v1.writer_epoch(singleton boolean PRIMARY KEY CHECK(singleton),phase text NOT NULL,generation bigint NOT NULL,login_oid oid NOT NULL,candidate_sha256 text NOT NULL,retired_login_ids text NOT NULL)`,
		"ALTER TABLE newapi_account_admission_control_v1.writer_epoch OWNER TO " + controlRole,
		"GRANT EXECUTE ON FUNCTION pg_catalog.pg_control_system() TO " + controlRole,
	} {
		require.NoError(t, admin.Exec(statement).Error, "fixture statement")
	}
	// Read the exact already-reviewed installer body, not a weaker test guard.
	installer, err := os.ReadFile("../../ops/upgrade/billing-account-admission-writer-epoch-install-v1.sql")
	require.NoError(t, err)
	_, function, found := strings.Cut(string(installer), "CREATE FUNCTION newapi_account_admission_control_v1.require_writer_epoch(")
	require.True(t, found)
	function, _, found = strings.Cut(function, "$epochbody$;")
	require.True(t, found)
	require.NoError(t, admin.Exec("CREATE FUNCTION newapi_account_admission_control_v1.require_writer_epoch("+function+"$epochbody$;").Error)
	for _, statement := range []string{
		"ALTER FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) OWNER TO " + controlRole,
		"REVOKE ALL ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) FROM PUBLIC",
		"GRANT EXECUTE ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) TO " + runtimeRole,
	} {
		require.NoError(t, admin.Exec(statement).Error)
	}
	var databaseOID, loginOID, ownerOID, retiredOID int64
	require.NoError(t, admin.Raw("SELECT oid::bigint FROM pg_catalog.pg_database WHERE datname=current_database()").Scan(&databaseOID).Error)
	for _, query := range []struct {
		name string
		into *int64
	}{{runtimeRole, &loginOID}, {controlRole, &ownerOID}, {retiredRole, &retiredOID}} {
		require.NoError(t, admin.Raw("SELECT oid::bigint FROM pg_catalog.pg_roles WHERE rolname=?", query.name).Scan(query.into).Error)
	}
	executablePath, err := os.Executable()
	require.NoError(t, err)
	executable, err := os.Open(executablePath)
	require.NoError(t, err)
	hash := sha256.New()
	_, err = io.Copy(hash, executable)
	require.NoError(t, err)
	require.NoError(t, executable.Close())
	cfg := map[string]any{"version": "ordinary-wallet-v1", "system_identifier": systemID, "database_oid": databaseOID,
		"login_oid": loginOID, "owner_oid": ownerOID, "generation": int64(1), "candidate_sha256": hex.EncodeToString(hash.Sum(nil)), "retired_login_oids": []int64{retiredOID}}
	require.NoError(t, admin.Exec(`INSERT INTO newapi_account_admission_control_v1.writer_epoch VALUES(true,'qualified',1,?,?,?)`, loginOID, cfg["candidate_sha256"], fmt.Sprintf("[%d]", retiredOID)).Error)
	parsed.User = url.User(runtimeRole)
	runtimeDB, err := gorm.Open(postgres.New(postgres.Config{DSN: parsed.String(), PreferSimpleProtocol: true}), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	pool, err := runtimeDB.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(12)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	model.DB, model.LOG_DB = runtimeDB, runtimeDB
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	common.RedisEnabled, common.BatchUpdateEnabled = false, false
	common.LogConsumeEnabled = true
	common.IsMasterNode = false
	t.Setenv("LOG_SQL_DSN", "")
	require.NoError(t, model.InitLogDB())
	require.NoError(t, i18n.Init())
	require.NoError(t, walletmodule.RegisterRuntime())
	factories := moneyport.NewFactoryRegistry()
	require.NoError(t, service.RegisterHostFundingFactories(factories))
	require.NoError(t, walletmodule.RegisterFundingFactory(factories))
	require.NoError(t, service.ConfigureFundingFactoryRegistry(factories))
	constant.CountToken = true
	operation_setting.GetQuotaSetting().OutputReserveMode = "off"
	service.InitHttpClient()
	return admin, cfg
}

func TestBillingAccountAdmissionRuntimePGHTTP(t *testing.T) {
	admin, cfg := newBillingAdmissionPGFixture(t)
	var calls, otherOriginCalls atomic.Int32
	var responseGate struct {
		sync.Mutex
		entered chan struct{}
		release chan struct{}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/v1/chat/completions", r.URL.Path)
		require.Empty(t, r.Header.Get("Idempotency-Key"))
		_, _ = io.Copy(io.Discard, r.Body)
		responseGate.Lock()
		entered, release := responseGate.entered, responseGate.release
		responseGate.Unlock()
		if entered != nil {
			close(entered)
			<-release
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`)
	}))
	defer server.Close()
	otherServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherOriginCalls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer otherServer.Close()
	target, err := url.Parse(server.URL + "/v1/chat/completions")
	require.NoError(t, err)
	cfg["allowed_upstream_origins"] = []string{server.URL, otherServer.URL, "https://api.openai.com"}
	encodeConfig := func() string { b, err := common.Marshal(cfg); require.NoError(t, err); return string(b) }
	actualCandidate := cfg["candidate_sha256"]
	unrelated := sha256.Sum256([]byte("another-executable-with-the-same-operator-manifest"))
	cfg["candidate_sha256"] = hex.EncodeToString(unrelated[:])
	require.NoError(t, admin.Exec("UPDATE newapi_account_admission_control_v1.writer_epoch SET candidate_sha256=?", cfg["candidate_sha256"]).Error)
	require.ErrorIs(t, service.ConfigureBillingAccountAdmissionRuntime(encodeConfig()), model.ErrBillingAccountAdmissionUnavailable,
		"an internally consistent manifest and epoch cannot enable a different running executable")
	cfg["candidate_sha256"] = actualCandidate
	require.NoError(t, admin.Exec("UPDATE newapi_account_admission_control_v1.writer_epoch SET candidate_sha256=?", actualCandidate).Error)
	for _, field := range []string{"system_identifier", "database_oid", "login_oid", "owner_oid", "generation", "candidate_sha256"} {
		before := cfg[field]
		switch value := before.(type) {
		case string:
			cfg[field] = strings.Repeat("1", len(value))
		case int64:
			cfg[field] = value + 1
		}
		require.ErrorIs(t, service.ConfigureBillingAccountAdmissionRuntime(encodeConfig()), model.ErrBillingAccountAdmissionUnavailable, field)
		cfg[field] = before
	}
	var runtimeRole string
	require.NoError(t, model.DB.Raw("SELECT current_user").Scan(&runtimeRole).Error)
	require.Regexp(t, `^aa_runtime_[a-f0-9]{24}$`, runtimeRole)
	require.NoError(t, admin.Exec("GRANT UPDATE ON public.billing_account_admission_policies TO "+runtimeRole).Error)
	require.ErrorIs(t, service.ConfigureBillingAccountAdmissionRuntime(encodeConfig()), model.ErrBillingAccountAdmissionUnavailable)
	require.NoError(t, admin.Exec("REVOKE UPDATE ON public.billing_account_admission_policies FROM "+runtimeRole).Error)
	var relationCount int
	require.NoError(t, admin.Raw(`SELECT count(*) FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public'`).Scan(&relationCount).Error)
	require.Less(t, relationCount, 1021)
	// Exercise the actual definer's bounded catalog scan, then retain the
	// complete application's measured relation count while admitting requests.
	padding := 4097 - relationCount
	require.NoError(t, admin.Exec(fmt.Sprintf(`DO $qa$ BEGIN FOR i IN 1..%d LOOP EXECUTE 'CREATE VIEW public.aa_epoch_bound_'||i::text||' AS SELECT 1 AS value'; END LOOP; END $qa$`, padding)).Error)
	var observedRelations int
	require.NoError(t, admin.Raw(`SELECT count(*) FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public'`).Scan(&observedRelations).Error)
	require.Equal(t, 4097, observedRelations)
	require.ErrorIs(t, service.ConfigureBillingAccountAdmissionRuntime(encodeConfig()), model.ErrBillingAccountAdmissionUnavailable)
	keep := 1021 - relationCount
	require.NoError(t, admin.Exec(fmt.Sprintf(`DO $qa$ BEGIN FOR i IN %d..%d LOOP EXECUTE 'DROP VIEW public.aa_epoch_bound_'||i::text; END LOOP; END $qa$`, keep+1, padding)).Error)
	require.NoError(t, admin.Raw(`SELECT count(*) FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public'`).Scan(&observedRelations).Error)
	require.Equal(t, 1021, observedRelations)
	require.NoError(t, service.ConfigureBillingAccountAdmissionRuntime(encodeConfig()))
	t.Log("restricted runtime admitted 1021 public relations and refused 4097; original owner/role/privilege checks retained")
	require.ErrorIs(t, service.ConfigureBillingAccountAdmissionRuntime(""), model.ErrBillingAccountAdmissionUnavailable)
	require.Error(t, model.DB.Exec("UPDATE public.billing_account_admission_policies SET enabled=true").Error)
	require.Error(t, model.DB.Exec("SELECT * FROM newapi_account_admission_control_v1.writer_epoch").Error)
	for id := 1; id <= 7; id++ {
		require.NoError(t, admin.Create(&model.User{Id: id, Username: fmt.Sprintf("admission-%d", id), AffCode: fmt.Sprintf("admission-%d", id), Status: common.UserStatusEnabled, Quota: 10000, QuotaPaid: 10000, CacheRevision: 1}).Error)
		for key := 1; key <= 2; key++ {
			require.NoError(t, admin.Create(&model.Token{Id: id*10 + key, UserId: id, Key: fmt.Sprintf("synthetic-%d-%d", id, key), Status: common.TokenStatusEnabled, RemainQuota: 10000, ExpiredTime: -1, CacheRevision: 1}).Error)
		}
		require.NoError(t, admin.Exec(`INSERT INTO public.billing_account_admission_policies VALUES(?,true,1,1000,1)`, id).Error)
	}
	const body = `{"model":"gpt-4","messages":[{"role":"user","content":"hi"}],"max_tokens":20}`
	var beforePin func(*gin.Context)
	var beforePlugins func(*gin.Context)
	awaitRefund := func(t *testing.T, requestID string) {
		t.Helper()
		require.Eventually(t, func() bool {
			var r model.BillingFinalization
			return admin.Where("request_id=?", requestID).First(&r).Error == nil && r.State == model.BillingRefunded
		}, 5*time.Second, 20*time.Millisecond)
	}
	run := func(t *testing.T, id, key int, requestID, path, payload string, afterHold func(*gin.Context, *relaycommon.RelayInfo)) *types.NewAPIError {
		t.Helper()
		var result *types.NewAPIError
		engine := gin.New()
		engine.POST(path, func(c *gin.Context) {
			c.Set("id", id)
			c.Set(common.RequestIdKey, requestID)
			c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), common.RequestIdKey, requestID))
			settings := dto.UserSetting{BillingPreference: "wallet_only"}
			common.SetContextKey(c, constant.ContextKeyUserId, id)
			common.SetContextKey(c, constant.ContextKeyTokenId, id*10+key)
			common.SetContextKey(c, constant.ContextKeyTokenKey, fmt.Sprintf("synthetic-%d-%d", id, key))
			common.SetContextKey(c, constant.ContextKeyTokenUnlimited, false)
			common.SetContextKey(c, constant.ContextKeyUserSetting, settings)
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
			common.SetContextKey(c, constant.ContextKeyChannelKey, "synthetic-provider-key")
			if beforePin != nil {
				beforePin(c)
			}
			if result = service.PinBillingAccountAdmissionIngress(c); result != nil {
				return
			}
			if beforePlugins != nil {
				beforePlugins(c)
			}
			if _, _, result = requestplugin.Ingress(c, types.RelayFormatOpenAI); result != nil {
				return
			}
			var request dto.GeneralOpenAIRequest
			require.NoError(t, common.UnmarshalBodyReusable(c, &request))
			common.SetContextKey(c, constant.ContextKeyOriginalModel, request.Model)
			info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAI, &request, nil)
			require.NoError(t, err)
			require.Nil(t, info.ChannelMeta, "real constructor defers channel metadata until after ordinary billing")
			info.PriceData = hosttypes.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}
			info.SetEstimatePromptTokens(10)
			if result = service.ValidateBillingAccountAdmissionRequest(c, info); result != nil {
				return
			}
			if result = service.PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}); result != nil {
				return
			}
			if result = service.PreConsumeBilling(c, info.PriceData.QuotaToPreConsume, info); result != nil {
				return
			}
			afterHold(c, info)
		})
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(httptest.NewRecorder(), req)
		return result
	}
	sendBody := func(t *testing.T, c *gin.Context, info *relaycommon.RelayInfo, payload string) error {
		req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, target.String(), strings.NewReader(payload))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+info.ApiKey)
		resp, err := doRequest(c, req, info)
		if resp != nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
		return err
	}
	send := func(t *testing.T, c *gin.Context, info *relaycommon.RelayInfo) error {
		return sendBody(t, c, info, body)
	}
	ledgerCount := func(t *testing.T, requestID string) int64 {
		t.Helper()
		var count int64
		require.NoError(t, admin.Model(&model.BalanceLedger{}).Where("request_id=?", requestID).Count(&count).Error)
		return count
	}
	trace := func(t *testing.T, c *gin.Context, info *relaycommon.RelayInfo) string {
		t.Helper()
		other := model.NewLogOther()
		service.AppendRelayLogAdminInfo(c, info, other)
		adminInfo, ok := other.Snapshot()["admin_info"].(map[string]any)
		require.True(t, ok)
		raw, err := common.Marshal(adminInfo["account_admission"])
		require.NoError(t, err)
		return string(raw)
	}
	t.Run("actual ordinary session and one native send", func(t *testing.T) {
		require.Nil(t, run(t, 1, 1, "admission-real", "/v1/chat/completions", body, func(c *gin.Context, info *relaycommon.RelayInfo) {
			require.Equal(t, "enforce", info.OutputReservation.Mode)
			c.Set("account_admission", map[string]any{"writer_generation": 999, "upstream_origin": "https://forged.invalid"})
			c.Request.Header.Set("X-Account-Admission-Writer-Generation", "999")
			require.Equal(t, "null", trace(t, c, info), "a hold and request-supplied diagnostics do not witness a send")
			duplicate := run(t, 1, 1, "admission-real", "/v1/chat/completions", body, func(*gin.Context, *relaycommon.RelayInfo) { t.Fatal("replayed initial hold became dispatch authority") })
			require.NotNil(t, duplicate)
			require.Equal(t, http.StatusServiceUnavailable, duplicate.StatusCode)
			initialQuota, initialLedger := info.Billing.GetPreConsumedQuota(), ledgerCount(t, info.RequestId)
			require.GreaterOrEqual(t, initialQuota, len(body)+20)
			require.NoError(t, send(t, c, info))
			require.Equal(t, initialQuota, info.Billing.GetPreConsumedQuota(), "normal final inspection must be covered by the initial native budget")
			require.Equal(t, initialLedger, ledgerCount(t, info.RequestId), "policy revalidation must not create a redundant wallet debit")
			require.Equal(t, int32(1), calls.Load())
			expectedTrace := fmt.Sprintf(`{"version":"ordinary-wallet-v1","policy_revision":1,"writer_generation":1,"upstream_origin":%q,"response_received":true}`, server.URL)
			require.JSONEq(t, expectedTrace, trace(t, c, info))
			copied := *info
			require.Equal(t, "null", trace(t, c, &copied), "a copied RelayInfo cannot borrow the session's diagnostic witness")
			require.Error(t, send(t, c, info))
			require.Equal(t, int32(1), calls.Load())
			require.NoError(t, info.Billing.Settle(3))
			require.NoError(t, info.Billing.Settle(3))
			other := service.GenerateTextOtherInfo(c, info, 1, 1, 1, 0, 0, 0, 1)
			model.RecordConsumeLog(c, 1, model.RecordConsumeLogParams{TokenId: 11, ModelName: "gpt-4", Quota: 3, PromptTokens: 1, CompletionTokens: 2, Other: other})
			var persisted model.Log
			require.NoError(t, admin.Where("request_id=? AND type=?", info.RequestId, model.LogTypeConsume).First(&persisted).Error)
			var logged map[string]any
			require.NoError(t, common.UnmarshalJsonStr(persisted.Other, &logged))
			loggedTrace, err := common.Marshal(logged["admin_info"].(map[string]any)["account_admission"])
			require.NoError(t, err)
			require.JSONEq(t, expectedTrace, string(loggedTrace), "the actual PG consume log carries the checked native attempt")
		}))
		var owner model.BillingFinalization
		require.NoError(t, admin.Where("request_id=?", "admission-real").First(&owner).Error)
		require.Equal(t, model.BillingSettled, owner.State)
		var paid, remaining int
		require.NoError(t, admin.Raw("SELECT quota_paid FROM public.users WHERE id=1").Scan(&paid).Error)
		require.NoError(t, admin.Raw("SELECT remain_quota FROM public.tokens WHERE id=11").Scan(&remaining).Error)
		require.Equal(t, 9997, paid)
		require.Equal(t, 9997, remaining)
	})
	t.Run("same account second key refuses without debit", func(t *testing.T) {
		require.Nil(t, run(t, 2, 1, "admission-held", "/v1/chat/completions", body, func(c *gin.Context, info *relaycommon.RelayInfo) {
			denied := run(t, 2, 2, "admission-denied", "/v1/chat/completions", body, func(*gin.Context, *relaycommon.RelayInfo) { t.Fatal("cap admitted a second owner") })
			require.NotNil(t, denied)
			require.Equal(t, http.StatusTooManyRequests, denied.StatusCode)
			var owners, ledger int64
			require.NoError(t, admin.Model(&model.BillingFinalization{}).Where("request_id=?", "admission-denied").Count(&owners).Error)
			require.NoError(t, admin.Model(&model.BalanceLedger{}).Where("request_id=?", "admission-denied").Count(&ledger).Error)
			require.Zero(t, owners)
			require.Zero(t, ledger)
			info.Billing.Refund(c)
			awaitRefund(t, "admission-held")
		}))
		require.Nil(t, run(t, 2, 2, "admission-after-refund", "/v1/chat/completions", body, func(c *gin.Context, info *relaycommon.RelayInfo) { require.NoError(t, info.Billing.Settle(0)) }))
	})
	t.Run("cross key concurrent admission is atomic", func(t *testing.T) {
		start, admitted, release := make(chan struct{}), make(chan struct{}, 2), make(chan struct{})
		results := make(chan *types.NewAPIError, 2)
		for key := 1; key <= 2; key++ {
			go func(key int) {
				<-start
				results <- run(t, 5, key, fmt.Sprintf("admission-race-%d", key), "/v1/chat/completions", body, func(c *gin.Context, info *relaycommon.RelayInfo) {
					admitted <- struct{}{}
					<-release
					info.Billing.Refund(c)
					awaitRefund(t, info.RequestId)
				})
			}(key)
		}
		close(start)
		select {
		case <-admitted:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("neither concurrent writer admitted")
		}
		select {
		case denied := <-results:
			require.NotNil(t, denied)
			require.Equal(t, http.StatusTooManyRequests, denied.StatusCode)
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("second writer did not refuse")
		}
		close(release)
		require.Nil(t, <-results)
		require.Empty(t, admitted)
	})
	t.Run("initial native budget refuses before any owner or debit", func(t *testing.T) {
		require.NoError(t, admin.Exec("UPDATE public.billing_account_admission_policies SET max_pending=10,max_reserved_quota=40 WHERE user_id=6").Error)
		denied := run(t, 6, 1, "admission-initial-budget", "/v1/chat/completions", body, func(*gin.Context, *relaycommon.RelayInfo) { t.Fatal("underfunded native request reached a hold") })
		require.NotNil(t, denied)
		require.Equal(t, http.StatusTooManyRequests, denied.StatusCode)
		var owners int64
		require.NoError(t, admin.Model(&model.BillingFinalization{}).Where("request_id=?", "admission-initial-budget").Count(&owners).Error)
		require.Zero(t, owners)
		require.Zero(t, ledgerCount(t, "admission-initial-budget"))
		require.Equal(t, int32(1), calls.Load())
	})
	t.Run("unexpected actual wire growth still refuses before HTTP", func(t *testing.T) {
		require.NoError(t, admin.Exec("UPDATE public.billing_account_admission_policies SET max_reserved_quota=150 WHERE user_id=6").Error)
		require.Nil(t, run(t, 6, 1, "admission-wire-budget", "/v1/chat/completions", body, func(c *gin.Context, info *relaycommon.RelayInfo) {
			initialQuota, initialLedger := info.Billing.GetPreConsumedQuota(), ledgerCount(t, info.RequestId)
			require.Less(t, initialQuota, 150)
			// Semantically identical JSON can still exceed the predicted byte
			// bound. The actual final body must trigger a real cap check.
			err := sendBody(t, c, info, body[:len(body)-1]+strings.Repeat(" ", 512)+"}")
			require.ErrorIs(t, err, model.ErrBillingAccountAdmissionLimit)
			require.Equal(t, initialQuota, info.Billing.GetPreConsumedQuota())
			require.Equal(t, initialLedger, ledgerCount(t, info.RequestId), "failed growth rolls back every staged wallet operation")
			require.Equal(t, "null", trace(t, c, info), "refused growth never produces a dispatch trace")
			require.Equal(t, int32(1), calls.Load())
			info.Billing.Refund(c)
			awaitRefund(t, info.RequestId)
		}))
	})
	t.Run("unsupported ingress never reaches hold", func(t *testing.T) {
		for _, path := range []string{"/v1/messages", "/v1/responses", "/v1/images/generations", "/pg/chat/completions"} {
			require.NotNil(t, run(t, 1, 1, "unsupported", ""+path, body, func(*gin.Context, *relaycommon.RelayInfo) { t.Fatal("unsupported hold") }))
		}
		require.NotNil(t, run(t, 1, 1, "media", "/v1/chat/completions", `{"model":"gpt-4","messages":[{"role":"user","content":[{"type":"image_url","image_url":"https://invalid.example"}]}],"max_tokens":20}`, func(*gin.Context, *relaycommon.RelayInfo) { t.Fatal("media hold") }))
		require.Equal(t, int32(1), calls.Load())
	})
	t.Run("unsupported funding rejected before body or hold", func(t *testing.T) {
		defer func() { beforePin = nil }()
		for _, funding := range []string{"subscription_only", "subscription_first", "wallet_first"} {
			beforePin = func(c *gin.Context) {
				common.SetContextKey(c, constant.ContextKeyUserSetting, dto.UserSetting{BillingPreference: funding})
			}
			denied := run(t, 1, 1, "unsupported-funding", "/v1/chat/completions", body, func(*gin.Context, *relaycommon.RelayInfo) { t.Fatal("unsupported funding hold") })
			require.NotNil(t, denied)
			require.Equal(t, http.StatusServiceUnavailable, denied.StatusCode)
		}
	})
	t.Run("actual body cannot borrow a safe GetBody proof", func(t *testing.T) {
		require.Nil(t, run(t, 1, 1, "admission-body-mismatch", "/v1/chat/completions", body, func(c *gin.Context, info *relaycommon.RelayInfo) {
			actual := strings.Replace(body, `"max_tokens":20`, `"max_tokens":200`, 1)
			req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, target.String(), strings.NewReader(actual))
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer "+info.ApiKey)
			req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(body)), nil }
			_, err = doRequest(c, req, info)
			require.Error(t, err)
			require.Equal(t, int32(1), calls.Load())
			info.Billing.Refund(c)
			awaitRefund(t, info.RequestId)
		}))
	})
	t.Run("final origin remains bound to its initial channel", func(t *testing.T) {
		require.Nil(t, run(t, 1, 1, "admission-origin-mismatch", "/v1/chat/completions", body, func(c *gin.Context, info *relaycommon.RelayInfo) {
			// Both destinations are explicitly allowed by startup. A live
			// request cannot move its existing authorization to the other one.
			info.ChannelBaseUrl = otherServer.URL
			req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, otherServer.URL+"/v1/chat/completions", strings.NewReader(body))
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer "+info.ApiKey)
			_, err = doRequest(c, req, info)
			require.Error(t, err)
			require.Zero(t, otherOriginCalls.Load())
			info.Billing.Refund(c)
			awaitRefund(t, info.RequestId)
		}))
	})
	t.Run("plugins refuse at ingress and negative snapshot stays frozen", func(t *testing.T) {
		old, err := common.Marshal(request_plugin_setting.GetInstances())
		require.NoError(t, err)
		update := func(raw string) {
			_, err := config.GlobalConfig.Update("request_plugin_setting", map[string]string{"instances": raw})
			require.NoError(t, err)
		}
		defer func() { beforePlugins = nil; update(string(old)) }()
		const enabled = `[{"id":"synthetic-enabled","plugin":"synthetic-missing","enabled":true,"global":true}]`
		update(enabled)
		require.NotNil(t, run(t, 1, 1, "admission-plugin-denied", "/v1/chat/completions", body, func(*gin.Context, *relaycommon.RelayInfo) { t.Fatal("plugin request reached billing") }))
		update(`[]`)
		beforePlugins = func(*gin.Context) { update(enabled) }
		require.Nil(t, run(t, 1, 1, "admission-plugin-frozen", "/v1/chat/completions", body, func(c *gin.Context, info *relaycommon.RelayInfo) { require.NoError(t, info.Billing.Settle(0)) }))
	})
	t.Run("connection failure cannot claim a native response witness", func(t *testing.T) {
		otherServer.Close()
		beforePin = func(c *gin.Context) { common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, otherServer.URL) }
		defer func() { beforePin = nil }()
		require.Nil(t, run(t, 1, 1, "admission-no-response", "/v1/chat/completions", body, func(c *gin.Context, info *relaycommon.RelayInfo) {
			req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, otherServer.URL+"/v1/chat/completions", strings.NewReader(body))
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer "+info.ApiKey)
			response, err := doRequest(c, req, info)
			require.Error(t, err)
			require.Nil(t, response)
			require.Equal(t, "null", trace(t, c, info))
			require.Zero(t, otherOriginCalls.Load())
			info.Billing.Refund(c)
			awaitRefund(t, info.RequestId)
		}))
	})
	t.Run("covered final wire timeout is not a balance refusal", func(t *testing.T) {
		var userBefore model.User
		var tokenBefore model.Token
		require.NoError(t, admin.First(&userBefore, 1).Error)
		require.NoError(t, admin.First(&tokenBefore, 11).Error)
		const requestID = "admission-final-timeout"
		require.Nil(t, run(t, 1, 1, requestID, "/v1/chat/completions", body, func(c *gin.Context, info *relaycommon.RelayInfo) {
			held, callsBefore := info.Billing.GetPreConsumedQuota(), calls.Load()
			require.GreaterOrEqual(t, held, len(body)+20)
			initialLedger := ledgerCount(t, requestID)
			blocker := admin.Begin()
			require.NoError(t, blocker.Error)
			defer blocker.Rollback()
			require.NoError(t, blocker.Exec("SELECT id FROM public.users WHERE id=1 FOR UPDATE").Error)
			// The ordinary reservation's real five-second context expires while
			// waiting for this same user lock. No injected sender or error stub.
			err := send(t, c, info)
			var apiErr *types.NewAPIError
			require.ErrorAs(t, err, &apiErr)
			require.ErrorIs(t, apiErr, context.DeadlineExceeded)
			require.Equal(t, http.StatusInternalServerError, apiErr.StatusCode)
			require.Equal(t, types.ErrorCodeUpdateDataError, apiErr.GetErrorCode())
			require.True(t, types.IsSkipRetryError(apiErr))
			require.NotContains(t, apiErr.ToOpenAIError().Message, "context deadline exceeded")
			require.Equal(t, callsBefore, calls.Load())
			require.Equal(t, held, info.Billing.GetPreConsumedQuota())
			require.Equal(t, initialLedger, ledgerCount(t, requestID))
			require.Equal(t, "null", trace(t, c, info))
			info.Billing.Refund(c)
			var ready model.BillingFinalization
			require.NoError(t, admin.First(&ready, "request_id=?", requestID).Error)
			require.Equal(t, model.BillingRefundReady, ready.State,
				"a failed final reserve must persist unused ownership while the original User lock remains unavailable")
			require.Equal(t, held, ready.SourceHeld)
			require.Equal(t, held, ready.TokenHeld)
			require.Zero(t, ready.ActualQuota)
			require.Empty(t, ready.SettlementRecovery)
			require.Equal(t, initialLedger, ledgerCount(t, requestID), "intent cannot refund ahead of the financial lock")
			require.Equal(t, callsBefore, calls.Load())
			require.NoError(t, blocker.Rollback().Error)
			awaitRefund(t, requestID)
		}))
		var userAfter model.User
		var tokenAfter model.Token
		require.NoError(t, admin.First(&userAfter, 1).Error)
		require.NoError(t, admin.First(&tokenAfter, 11).Error)
		require.Equal(t, userBefore.Quota, userAfter.Quota)
		require.Equal(t, userBefore.QuotaPaid, userAfter.QuotaPaid)
		require.Equal(t, tokenBefore.RemainQuota, tokenAfter.RemainQuota)
		require.Equal(t, tokenBefore.UsedQuota, tokenAfter.UsedQuota)
	})
	t.Run("zero bump stale policy refuses before send", func(t *testing.T) {
		require.Nil(t, run(t, 3, 1, "admission-revised", "/v1/chat/completions", body, func(c *gin.Context, info *relaycommon.RelayInfo) {
			require.NoError(t, admin.Exec("UPDATE public.billing_account_admission_policies SET revision=2 WHERE user_id=3").Error)
			require.ErrorIs(t, info.Billing.ReserveBeforeSubmit(info.Billing.GetPreConsumedQuota()), model.ErrBillingAccountAdmissionUnavailable)
			require.Error(t, send(t, c, info))
			require.Equal(t, int32(1), calls.Load())
			info.Billing.Refund(c)
			awaitRefund(t, info.RequestId)
		}))
	})
	t.Run("native stream serialization is covered by its first hold", func(t *testing.T) {
		const streamBody = `{"model":"gpt-4","messages":[{"role":"user","name":"guest","content":[{"type":"text","text":"你好 🙂 <>&"}]}],"max_tokens":20,"stream":true}`
		require.Nil(t, run(t, 1, 1, "admission-stream-budget", "/v1/chat/completions", streamBody, func(c *gin.Context, info *relaycommon.RelayInfo) {
			original := info.Request.(*dto.GeneralOpenAIRequest)
			require.Nil(t, original.StreamOptions, "prediction must not modify the original request")
			wire := *original
			wire.StreamOptions = &dto.StreamOptions{IncludeUsage: true}
			encoded, err := common.Marshal(&wire)
			require.NoError(t, err)
			initialQuota, initialLedger := info.Billing.GetPreConsumedQuota(), ledgerCount(t, info.RequestId)
			require.GreaterOrEqual(t, initialQuota, len(encoded)+20)
			require.NoError(t, sendBody(t, c, info, string(encoded)))
			require.Equal(t, initialQuota, info.Billing.GetPreConsumedQuota())
			require.Equal(t, initialLedger, ledgerCount(t, info.RequestId))
			require.Nil(t, original.StreamOptions)
			require.NoError(t, info.Billing.Settle(3))
		}))
		require.Equal(t, int32(2), calls.Load())
	})
	t.Run("epoch rotation waits for the actual native attempt", func(t *testing.T) {
		responseGate.Lock()
		responseGate.entered, responseGate.release = make(chan struct{}), make(chan struct{})
		entered, release := responseGate.entered, responseGate.release
		responseGate.Unlock()
		done := make(chan *types.NewAPIError, 1)
		go func() {
			done <- run(t, 7, 1, "admission-rotation-lock", "/v1/chat/completions", body, func(c *gin.Context, info *relaycommon.RelayInfo) {
				require.NoError(t, send(t, c, info))
				require.NoError(t, info.Billing.Settle(3))
			})
		}()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("native attempt did not reach the configured loopback listener")
		}
		// A real competing transaction cannot acquire the epoch update lock
		// while the old native sender is waiting for upstream response headers.
		err := admin.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("SET LOCAL lock_timeout='150ms'").Error; err != nil {
				return err
			}
			return tx.Exec("UPDATE newapi_account_admission_control_v1.writer_epoch SET generation=2 WHERE singleton").Error
		})
		require.Error(t, err)
		close(release)
		require.Nil(t, <-done)
		responseGate.Lock()
		responseGate.entered, responseGate.release = nil, nil
		responseGate.Unlock()
		require.Equal(t, int32(3), calls.Load())
	})
	t.Run("old generation cannot send an already covered request", func(t *testing.T) {
		require.Nil(t, run(t, 4, 1, "admission-epoch", "/v1/chat/completions", body, func(c *gin.Context, info *relaycommon.RelayInfo) {
			require.NoError(t, admin.Exec("UPDATE newapi_account_admission_control_v1.writer_epoch SET generation=2 WHERE singleton").Error)
			require.ErrorIs(t, info.Billing.ReserveBeforeSubmit(info.Billing.GetPreConsumedQuota()), model.ErrBillingAccountAdmissionUnavailable)
			require.Error(t, send(t, c, info))
			require.Equal(t, int32(3), calls.Load())
			info.Billing.Refund(c)
			awaitRefund(t, info.RequestId)
		}))
	})
}
