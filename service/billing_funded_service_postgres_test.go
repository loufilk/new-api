package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/internal/fundedhttp"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/requestpatch"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/model_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const fundedServiceChildEnv = "NEW_API_TEST_FUNDED_SERVICE_CHILD"
const fundedServiceProviderKey = "synthetic-funded-service-provider-credential"

type fundedServicePGFixture struct {
	admin   *gorm.DB
	service *fundedLaneService
	server  *httptest.Server
	user    model.User
	token   model.Token
	grants  []model.PaidLaneV1GrantRef
	sends   atomic.Int32
	headers atomic.Pointer[fundedServiceHeaderGate]
}

type fundedServiceHeaderGate struct {
	arrived chan struct{}
	release <-chan struct{}
}

// Startup authority is intentionally one-shot. The real installer and both
// runtime manifests execute in a joined subprocess, so this test cannot disable
// or replace another service test's active production configuration.
func TestFundedServicePostgres(t *testing.T) {
	if os.Getenv("TEST_POSTGRES_ADMIN_DSN") == "" || os.Getenv("TEST_FUNDED_POSTGRES_DSN") == "" {
		t.Skip("requires owned loopback PostgreSQL18.6 funded-service fixture")
	}
	if os.Getenv(fundedServiceChildEnv) == "" {
		executable, err := os.Executable()
		require.NoError(t, err)
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, executable, "-test.run=^TestFundedServicePostgres$", "-test.count=1", "-test.v", "-test.timeout=80s")
		command.Env = append(os.Environ(), fundedServiceChildEnv+"=1")
		command.WaitDelay = 2 * time.Second
		output, err := command.CombinedOutput()
		t.Logf("owned funded-service child:\n%s", output)
		require.NoError(t, ctx.Err())
		require.NoError(t, err)
		require.Contains(t, string(output), "funded-service-pg-verified")
		require.NotContains(t, string(output), "--- SKIP:")
		return
	}
	require.Equal(t, "1", os.Getenv(fundedServiceChildEnv))
	f := newFundedServicePGFixture(t)
	runFundedServiceCases(t, f)
	fmt.Println("funded-service-pg-verified")
}

func newFundedServicePGFixture(t *testing.T) *fundedServicePGFixture {
	t.Helper()
	u, err := url.Parse(os.Getenv("TEST_POSTGRES_ADMIN_DSN"))
	require.NoError(t, err)
	require.Equal(t, "postgres", u.Scheme)
	require.Equal(t, "/postgres", u.Path)
	require.True(t, net.ParseIP(u.Hostname()).IsLoopback())
	open := func(dsn string) *gorm.DB {
		db, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{Logger: logger.Discard})
		require.NoError(t, err)
		return db
	}
	closeDB := func(db *gorm.DB) { pool, err := db.DB(); require.NoError(t, err); require.NoError(t, pool.Close()) }
	bootstrap := open(u.String())
	t.Cleanup(func() { closeDB(bootstrap) })
	var version, system string
	require.NoError(t, bootstrap.Raw("SHOW server_version_num").Scan(&version).Error)
	require.Equal(t, "180006", version)
	require.NoError(t, bootstrap.Raw("SELECT system_identifier::text FROM pg_control_system()").Scan(&system).Error)
	var random [8]byte
	_, err = rand.Read(random[:])
	require.NoError(t, err)
	suffix := hex.EncodeToString(random[:])
	database := "funded_service_" + suffix
	runtimeRole, ownerRole, policyRole, retiredRole := "fs_run_"+suffix, "fs_owner_"+suffix, "fs_policy_"+suffix, "fs_old_"+suffix
	for _, role := range []struct{ name, login string }{{runtimeRole, "LOGIN"}, {ownerRole, "NOLOGIN"}, {policyRole, "NOLOGIN"}, {retiredRole, "NOLOGIN"}} {
		require.NoError(t, bootstrap.Exec("CREATE ROLE "+role.name+" "+role.login+" NOSUPERUSER NOINHERIT NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS").Error)
	}
	require.NoError(t, bootstrap.Exec("CREATE DATABASE "+database).Error)
	t.Cleanup(func() {
		require.NoError(t, bootstrap.Exec("DROP DATABASE "+database+" WITH (FORCE)").Error)
		for _, role := range []string{runtimeRole, policyRole, ownerRole, retiredRole} {
			require.NoError(t, bootstrap.Exec("DROP ROLE "+role).Error)
		}
	})
	u.Path = "/" + database
	adminDSN := u.String()
	admin := open(adminDSN)
	require.NoError(t, admin.AutoMigrate(&model.User{}, &model.Token{}, &model.Channel{}, &model.BillingFinalization{}, &model.BalanceLedgerOperation{}, &model.BalanceLedger{}, &model.Option{}, &model.BillingProjectionEvent{}, &model.BillingProjectionApplied{}, &model.BillingProjectionBucket{}))
	require.NoError(t, admin.AutoMigrate(model.BonusSourceModels()...))
	for _, statement := range []string{
		"REVOKE ALL ON DATABASE " + database + " FROM PUBLIC",
		"REVOKE ALL ON SCHEMA public FROM PUBLIC",
		"GRANT CONNECT ON DATABASE " + database + " TO " + runtimeRole,
		"GRANT USAGE ON SCHEMA public TO " + runtimeRole + "," + ownerRole + "," + policyRole,
		"REVOKE EXECUTE ON FUNCTION pg_catalog.pg_control_system() FROM PUBLIC",
		"GRANT EXECUTE ON FUNCTION pg_catalog.pg_control_system() TO " + ownerRole,
		"GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA public TO " + runtimeRole,
		"GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA public TO " + runtimeRole,
	} {
		require.NoError(t, admin.Exec(statement).Error)
	}
	f := &fundedServicePGFixture{user: model.User{Id: 740001, Username: "funded-service-test", Status: common.UserStatusEnabled,
		Quota: 1000, QuotaPaid: 1000, AuthVersion: 1, CacheRevision: 1, Group: "default"},
		token: model.Token{Id: 740002, UserId: 740001, Key: "synthetic-funded-service-user-key-00000000000000000000", Status: common.TokenStatusEnabled,
			RemainQuota: 1000, UsedQuota: 7, CacheRevision: 1, ExpiredTime: -1, Group: "default"}}
	require.NoError(t, admin.Create(&f.user).Error)
	require.NoError(t, admin.Create(&f.token).Error)
	require.NoError(t, admin.Create(&model.Channel{Id: 1, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "funded-service-upstream"}).Error)
	var groupVersionOptions int64
	require.NoError(t, admin.Model(&model.Option{}).Where("key=?", "GroupConfigVersion").Count(&groupVersionOptions).Error)
	require.Zero(t, groupVersionOptions, "a fresh installation has version zero without a stored option")
	var databaseOID, loginOID, ownerOID, retiredOID int64
	require.NoError(t, admin.Raw("SELECT oid FROM pg_database WHERE datname=current_database()").Scan(&databaseOID).Error)
	for name, target := range map[string]*int64{runtimeRole: &loginOID, ownerRole: &ownerOID, retiredRole: &retiredOID} {
		require.NoError(t, admin.Raw("SELECT oid FROM pg_roles WHERE rolname=?", name).Scan(target).Error)
	}
	executable, err := os.Open("/proc/self/exe")
	require.NoError(t, err)
	hash := sha256.New()
	_, err = io.Copy(hash, executable)
	require.NoError(t, err)
	require.NoError(t, executable.Close())
	candidate := hex.EncodeToString(hash.Sum(nil))
	cfg := model.FundedLaneRuntimeConfig{Version: "funded-lane-v1", SystemIdentifier: system, DatabaseOID: databaseOID, LoginOID: loginOID,
		OwnerOID: ownerOID, Generation: 1, CandidateSHA256: candidate, RetiredLoginOIDs: []int64{retiredOID}}
	psql := os.Getenv("TEST_FUNDED_PSQL")
	if psql == "" {
		psql = "/workspace/scratch/ed8fe8f9193a/runtime/pg18/usr/lib/postgresql/18/bin/psql"
	}
	require.True(t, filepath.IsAbs(psql))
	upgrade, err := filepath.Abs("../ops/upgrade/lane-runtime-v1")
	require.NoError(t, err)
	closeDB(admin)
	for _, file := range []string{"00-install-writer-epoch.sql", "01-install.sql"} {
		args := []string{"-Xq", adminDSN, "-v", "ON_ERROR_STOP=1", "-v", "lane_runtime=" + runtimeRole, "-v", "lane_owner=" + ownerRole,
			"-v", "lane_policy_owner=" + policyRole, "-v", "lane_system_identifier=" + system, "-v", fmt.Sprintf("lane_database_oid=%d", databaseOID),
			"-v", "lane_generation=1", "-v", "lane_candidate_sha256=" + candidate, "-v", fmt.Sprintf("lane_retired_login_ids=[%d]", retiredOID), "-f", filepath.Join(upgrade, file)}
		output, err := exec.Command(psql, args...).CombinedOutput()
		require.NoError(t, err, "%s: %s", file, output)
	}
	admin = open(adminDSN)
	t.Cleanup(func() { closeDB(admin) })
	f.admin = admin
	require.NoError(t, admin.Exec("INSERT INTO public.billing_account_admission_policies(user_id,enabled,max_pending,max_reserved_quota,revision) VALUES(?,true,8,400,1)", f.user.Id).Error)
	require.NoError(t, admin.Exec("INSERT INTO newapi_funded_lane_control_v1.accounts(user_id,enabled,policy_revision,max_pending,max_reserved_quota) VALUES(?,true,1,8,400)", f.user.Id).Error)
	u.User = url.User(runtimeRole)
	main := open(u.String())
	originalDB := model.DB
	model.DB = main
	t.Cleanup(func() { model.DB = originalDB; closeDB(main) })
	mainPool, err := main.DB()
	require.NoError(t, err)
	mainPool.SetMaxOpenConns(4)
	t.Setenv("SQL_DSN", u.String())
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.sends.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+fundedServiceProviderKey {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		wire, facts, err := decodeScopedChatBodyDTO(body)
		if err != nil || wire.Model != "gpt-4o-mini" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if gate := f.headers.Load(); gate != nil && bytes.Contains(body, []byte("held-headers")) {
			gate.arrived <- struct{}{}
			select {
			case <-gate.release:
			case <-r.Context().Done():
				return
			}
		}
		if facts.stream {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			stream := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(fundedCaptureStream, "128", "10"), "16", "5"), "144", "15")
			if bytes.Contains(body, []byte("partial")) {
				stream = strings.Split(stream, "data: [DONE]")[0]
			}
			_, _ = io.WriteString(w, stream)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(fundedCaptureBuffered, "128", "10"), "16", "5"), "144", "15"))
	}))
	t.Cleanup(f.server.Close)
	ordinary := map[string]any{"version": "ordinary-wallet-v1", "system_identifier": system, "database_oid": databaseOID, "login_oid": loginOID,
		"owner_oid": ownerOID, "generation": 1, "candidate_sha256": candidate, "retired_login_oids": []int64{retiredOID}, "allowed_upstream_origins": []string{f.server.URL}}
	manifest, err := common.Marshal(ordinary)
	require.NoError(t, err)
	constant.CountToken = true
	constant.ForceStreamOption = false
	require.NoError(t, ConfigureBillingAccountAdmissionRuntime(string(manifest)))
	credential := sha256.Sum256([]byte(fundedServiceProviderKey))
	providers := []FundedLaneProviderQualification{{ID: "owned-pg-native-fixture", EvidenceSHA256: strings.Repeat("a", 64),
		EvidenceReference: "owned-loopback-PG-fixture", Protocol: "native-openai-text-bounded-v1", ChannelID: 1, Origin: f.server.URL,
		Model: "gpt-4o-mini", CredentialSHA256: hex.EncodeToString(credential[:]), BillingPolicyVersion: "fixture-v1", MaxBilledInput: 40, MaxBilledOutput: 10}}
	manifest, err = common.Marshal(fundedLaneServiceConfig{Runtime: cfg, UserIDs: []int{f.user.Id}, Providers: providers, RequestConnections: 8, ControlConnections: 2, Trace: true})
	require.NoError(t, err)
	stop, err := ConfigureFundedLaneRuntime(t.Context(), string(manifest))
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		require.NoError(t, stop(ctx))
	})
	f.service = fundedLaneServing.Load()
	require.NotNil(t, f.service)
	for _, name := range []string{"service-a", "service-b"} {
		grant := model.PaidLaneV1GrantRef{LaneID: name, Epoch: 1, Generation: 1, UserID: f.user.Id, TokenID: f.token.Id,
			TokenFingerprint: model.BillingTokenFingerprint(f.token.Key), TokenRevision: 1, UserAuthVersion: 1, UserRevision: 1}
		receipt, err := f.service.runtime.FundGrant(t.Context(), grant, "fund-"+name, 500, time.Now().Add(time.Hour).Unix(), model.FundedLaneV1GrantLimits{MaxPending: 4, MaxReservedQuota: 200})
		require.NoError(t, err)
		require.True(t, receipt.Committed)
		f.grants = append(f.grants, grant)
	}
	return f
}

func (f *fundedServicePGFixture) session(t *testing.T, id string, stream bool, message string) (*gin.Context, *relaycommon.RelayInfo, *BillingSession, []byte) {
	t.Helper()
	body := []byte(fmt.Sprintf(`{"model":"gpt-4o-mini","messages":[{"role":"user","content":%q}],"max_tokens":10,"stream":%t}`, message, stream))
	return f.sessionBody(t, id, body)
}

func (f *fundedServicePGFixture) sessionBody(t *testing.T, id string, body []byte) (*gin.Context, *relaycommon.RelayInfo, *BillingSession, []byte) {
	t.Helper()
	var resultContext *gin.Context
	var resultInfo *relaycommon.RelayInfo
	var resultSession *BillingSession
	var wire []byte
	engine := gin.New()
	engine.POST("/v1/chat/completions", func(c *gin.Context) {
		c.Set("id", f.user.Id)
		c.Set(common.RequestIdKey, id)
		c.Request = c.Request.WithContext(context.WithValue(t.Context(), common.RequestIdKey, id))
		common.SetContextKey(c, constant.ContextKeyUserId, f.user.Id)
		common.SetContextKey(c, constant.ContextKeyTokenId, f.token.Id)
		common.SetContextKey(c, constant.ContextKeyTokenKey, f.token.Key)
		common.SetContextKey(c, constant.ContextKeyTokenUnlimited, false)
		common.SetContextKey(c, constant.ContextKeyUserSetting, dto.UserSetting{BillingPreference: "wallet_only"})
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
		common.SetContextKey(c, constant.ContextKeyChannelId, 1)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, f.server.URL)
		common.SetContextKey(c, constant.ContextKeyChannelKey, fundedServiceProviderKey)
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "gpt-4o-mini")
		common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		c.Set(model.GroupConfigVersionContextKey, int64(0))
		require.Nil(t, PinBillingAccountAdmissionIngress(c))
		require.True(t, FundedLaneUsesEscrow(c))
		var request dto.GeneralOpenAIRequest
		require.NoError(t, common.Unmarshal(body, &request))
		info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAI, &request, nil)
		require.NoError(t, err)
		require.Nil(t, info.ChannelMeta, "normal GenRelayInfo leaves channel initialization to admission")
		require.Nil(t, ValidateBillingAccountAdmissionRequest(c, info))
		require.NotNil(t, info.ChannelMeta)
		require.True(t, info.SupportStreamOptions)
		info.PriceData = hosttypes.PriceData{ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}
		meta := request.GetTokenCountMeta()
		promptTokens, err := CountRequestToken(c, meta, info)
		require.NoError(t, err)
		info.SetEstimatePromptTokens(promptTokens)
		require.Nil(t, PrepareTextOutputReservation(c, info, meta))
		require.Equal(t, "quoted", info.OutputReservation.Status)
		require.Greater(t, info.OutputReservation.InputEstimate, 40, "serialized-body prediction exceeds this provider's billed-input contract")
		s, apiErr := NewBillingSession(c, info, info.PriceData.QuotaToPreConsume)
		require.Nil(t, apiErr)
		require.NotNil(t, s)
		info.Billing = s
		require.True(t, IsFundedLaneSession(info))
		require.Equal(t, 50, s.GetPreConsumedQuota(), "the qualified input ceiling owns the lane hold")
		require.Greater(t, info.OutputReservation.EstimatedQuota, s.GetPreConsumedQuota())
		wire, apiErr = FundedLaneNativeRequestBody(c, info)
		require.Nil(t, apiErr)
		if info.IsStream {
			rendered, _, err := decodeScopedChatBodyDTO(wire)
			require.NoError(t, err)
			require.NotNil(t, rendered.StreamOptions)
			require.True(t, rendered.StreamOptions.IncludeUsage, "funded native proof cannot depend on FORCE_STREAM_OPTION")
		}
		outbound, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, f.server.URL+"/v1/chat/completions", bytes.NewReader(wire))
		require.NoError(t, err)
		require.Nil(t, ValidateTextOutputReservationHTTP(c, outbound, info))
		require.Equal(t, "reserved", info.OutputReservation.Status)
		require.Equal(t, 50, s.GetPreConsumedQuota())
		resultContext, resultInfo, resultSession = c, info, s
	})
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(httptest.NewRecorder(), request)
	require.NotNil(t, resultSession)
	return resultContext, resultInfo, resultSession, wire
}

func (f *fundedServicePGFixture) send(t *testing.T, c *gin.Context, info *relaycommon.RelayInfo, body []byte) (*http.Response, error) {
	t.Helper()
	return SendFundedLaneHTTPAttempt(c, info, body, f.server.URL+"/v1/chat/completions", func(ctx context.Context, frozen []byte) (*http.Response, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, f.server.URL+"/v1/chat/completions", bytes.NewReader(frozen))
		if err != nil {
			return nil, err
		}
		request.GetBody = nil
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+fundedServiceProviderKey)
		return fundedhttp.Client().Do(request)
	})
}

func runFundedServiceCases(t *testing.T, f *fundedServicePGFixture) {
	t.Run("read_only_discovery_keeps_escrow_only_key_enabled", func(t *testing.T) {
		for _, route := range []struct{ method, path string }{{http.MethodGet, "/v1/models"}, {http.MethodPost, "/unknown"}} {
			engine := gin.New()
			engine.Handle(route.method, route.path, func(c *gin.Context) {
				token, err := model.ValidateUserTokenIdentity(f.token.Key)
				require.NoError(t, err)
				require.Zero(t, token.RemainQuota)
				c.Set("id", f.user.Id)
				common.SetContextKey(c, constant.ContextKeyUserId, f.user.Id)
				common.SetContextKey(c, constant.ContextKeyTokenId, f.token.Id)
				common.SetContextKey(c, constant.ContextKeyTokenKey, f.token.Key)
				common.SetContextKey(c, constant.ContextKeyTokenUnlimited, false)
				apiErr := PinBillingAccountAdmissionIngress(c)
				if route.method == http.MethodGet {
					require.Nil(t, apiErr)
					require.True(t, FundedLaneUsesEscrow(c), "the auth budget gate must retain an enabled escrow-only Key")
				} else {
					require.NotNil(t, apiErr)
					require.False(t, FundedLaneUsesEscrow(c))
				}
			})
			engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(route.method, route.path, nil))
		}
		var token model.Token
		require.NoError(t, f.admin.First(&token, f.token.Id).Error)
		assert.Equal(t, common.TokenStatusEnabled, token.Status)
		assert.Zero(t, token.RemainQuota)
		grants, err := f.service.runtime.ActiveGrants(t.Context(), f.user.Id, f.token.Id, model.BillingTokenFingerprint(f.token.Key))
		require.NoError(t, err)
		assert.Len(t, grants, 2)
	})
	t.Run("default_zero_version_rejects_live_configuration_change", func(t *testing.T) {
		c, info, session, body := f.session(t, "funded-service-group-version", false, "synthetic")
		require.Zero(t, session.fundedLane.quote.GroupConfigVersion)
		before := make([]model.FundedLaneV1GrantSnapshot, len(f.grants))
		for i, grant := range f.grants {
			var err error
			before[i], err = f.service.runtime.SnapshotGrant(t.Context(), grant)
			require.NoError(t, err)
		}
		require.Error(t, f.admin.Create(&model.Option{Key: "GroupConfigVersion", Value: "1"}).Error,
			"the first version write must fence live grants just like update/delete")
		var options int64
		require.NoError(t, f.admin.Model(&model.Option{}).Where("key=?", "GroupConfigVersion").Count(&options).Error)
		assert.Zero(t, options)
		var owners int64
		require.NoError(t, f.admin.Model(&model.BillingFinalization{}).Where("request_id=?", info.RequestId).Count(&owners).Error)
		assert.Zero(t, owners, "preparing a session does not yet commit an owner or hold")
		for i, grant := range f.grants {
			after, err := f.service.runtime.SnapshotGrant(t.Context(), grant)
			require.NoError(t, err)
			assert.Equal(t, before[i], after)
		}
		response, err := f.send(t, c, info, body)
		require.NoError(t, err, "the unchanged default version remains usable")
		_, err = io.ReadAll(response.Body)
		require.NoError(t, err)
		require.NoError(t, response.Body.Close())
		require.NoError(t, session.Settle(15))
	})
	for _, native := range []struct{ name, body string }{
		{"absent_stream", `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"synthetic"}],"max_tokens":10}`},
		{"completion_cap", `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"synthetic"}],"max_completion_tokens":10}`},
		{"stream_usage_option", `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"synthetic"}],"max_tokens":10,"stream":true,"stream_options":{"include_usage":true}}`},
		{"text_blocks_and_store_false", `{"model":"gpt-4o-mini","messages":[{"role":"system","content":"synthetic"},{"role":"user","name":"caller","content":[{"type":"text","text":"synthetic"}]}],"max_tokens":10,"store":false}`},
	} {
		t.Run("native_dto_"+native.name, func(t *testing.T) {
			c, info, session, body := f.sessionBody(t, "funded-service-dto-"+native.name, []byte(native.body))
			response, err := f.send(t, c, info, body)
			require.NoError(t, err)
			_, err = io.ReadAll(response.Body)
			require.NoError(t, err)
			require.NoError(t, response.Body.Close())
			require.NoError(t, session.Settle(15))
		})
	}
	t.Run("native_body_preserves_private_request_across_generic_options", func(t *testing.T) {
		input := []byte(`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"synthetic"}],"max_tokens":10,"stream":true,"store":false}`)
		c, info, session, before := f.sessionBody(t, "funded-service-native-options", input)
		settings := model_setting.GetGlobalSettings()
		previous := settings.PassThroughRequestEnabled
		settings.PassThroughRequestEnabled = true
		t.Cleanup(func() { settings.PassThroughRequestEnabled = previous })
		info.ChannelSetting.PassThroughBodyEnabled = true
		info.ChannelOtherSettings.DisableStore = true
		after, apiErr := FundedLaneNativeRequestBody(c, info)
		require.Nil(t, apiErr)
		assert.Equal(t, before, after)
		assert.False(t, constant.ForceStreamOption)
		assert.Nil(t, info.Request.(*dto.GeneralOpenAIRequest).StreamOptions, "rendering cannot mutate the original DTO")
		response, err := f.send(t, c, info, after)
		require.NoError(t, err)
		_, err = io.ReadAll(response.Body)
		require.NoError(t, err)
		require.NoError(t, response.Body.Close())
		require.NoError(t, session.Settle(15))
	})
	t.Run("native_body_rejects_dto_and_plugin_binding_changes", func(t *testing.T) {
		for _, change := range []string{"dto", "plugin_headers", "parameter_override", "proxy"} {
			c, info, session, _ := f.session(t, "funded-service-native-reject-"+change, false, "synthetic")
			switch change {
			case "dto":
				info.Request.(*dto.GeneralOpenAIRequest).Messages[0].Content = "changed after admission"
			case "plugin_headers":
				info.RequestPluginHeaders = []requestpatch.Effect{{}}
			case "parameter_override":
				info.ParamOverride = map[string]any{"model": "changed"}
			case "proxy":
				info.ChannelSetting.Proxy = "http://127.0.0.1:1"
			}
			before := f.sends.Load()
			wire, apiErr := FundedLaneNativeRequestBody(c, info)
			require.NotNil(t, apiErr)
			assert.Nil(t, wire)
			assert.Equal(t, before, f.sends.Load())
			assert.False(t, session.fundedLane.reserveTried)
		}
	})
	t.Run("changed_final_binding_cannot_send_or_reserve", func(t *testing.T) {
		for _, change := range []string{"credential", "token", "request", "model", "body"} {
			c, info, session, body := f.session(t, "funded-service-reject-"+change, false, "synthetic")
			switch change {
			case "credential":
				info.ApiKey += "-changed"
			case "token":
				info.TokenKey += "-changed"
			case "request":
				info.RequestId += "-changed"
			case "model":
				info.UpstreamModelName = "gpt-4o"
			case "body":
				body = bytes.ReplaceAll(body, []byte("synthetic"), []byte("changed"))
			}
			before := f.sends.Load()
			_, err := f.send(t, c, info, body)
			require.Error(t, err)
			assert.Equal(t, before, f.sends.Load())
			assert.False(t, session.fundedLane.reserveTried)
		}
	})
	t.Run("written_requests_release_small_pool_before_slow_headers", func(t *testing.T) {
		const concurrency = 6
		pool := f.service.pools["funded_requests"]
		previous := pool.Stats().MaxOpenConnections
		pool.SetMaxOpenConns(2)
		t.Cleanup(func() { pool.SetMaxOpenConns(previous); pool.SetMaxIdleConns(previous) })
		release := make(chan struct{})
		var released sync.Once
		gate := &fundedServiceHeaderGate{arrived: make(chan struct{}, concurrency), release: release}
		f.headers.Store(gate)
		t.Cleanup(func() { released.Do(func() { close(release) }); f.headers.Store(nil) })
		type pending struct {
			context *gin.Context
			info    *relaycommon.RelayInfo
			session *BillingSession
			body    []byte
		}
		requests := make([]pending, 0, concurrency)
		perLane := [2]int{}
		for sequence := 0; len(requests) < concurrency; sequence++ {
			id := fmt.Sprintf("funded-service-held-headers-%d", sequence)
			digest := sha256.Sum256([]byte(id))
			lane := binary.LittleEndian.Uint64(digest[:8]) % 2
			if perLane[lane] == concurrency/2 {
				continue
			}
			perLane[lane]++
			c, info, session, body := f.session(t, id, false, "held-headers")
			requests = append(requests, pending{c, info, session, body})
		}
		type result struct {
			index    int
			response *http.Response
			err      error
		}
		done := make(chan result, concurrency)
		before := f.sends.Load()
		for index, request := range requests {
			go func() {
				response, err := f.send(t, request.context, request.info, request.body)
				done <- result{index, response, err}
			}()
		}
		bounded, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		for range concurrency {
			select {
			case <-gate.arrived:
			case premature := <-done:
				if premature.response != nil {
					_ = premature.response.Body.Close()
				}
				t.Fatalf("a request completed before the controlled headers barrier: %v", premature.err)
			case <-bounded.Done():
				t.Fatal("the two-connection pool retained transactions while waiting for headers")
			}
		}
		// Borrow the entire request pool while all six HTTP handlers are still
		// blocked. This proves release using the actual pool, not trace constants.
		first, err := pool.Conn(bounded)
		require.NoError(t, err)
		second, err := pool.Conn(bounded)
		if err != nil {
			_ = first.Close()
		}
		require.NoError(t, err)
		assert.Equal(t, 2, pool.Stats().InUse)
		assert.Empty(t, done)
		require.NoError(t, second.Close())
		require.NoError(t, first.Close())
		original := requests[0].session.fundedLane
		_, replacement, err := f.service.runtime.PrepareFencedDispatch(bounded, original.owner, original.quote.OutboundDigest, "192.0.2.1")
		require.Error(t, err)
		assert.Nil(t, replacement, "headers waiting cannot manufacture a second dispatcher")
		assert.EqualValues(t, concurrency, f.sends.Load()-before)
		released.Do(func() { close(release) })
		for range concurrency {
			var completed result
			select {
			case completed = <-done:
			case <-bounded.Done():
				t.Fatal(bounded.Err())
			}
			require.NoError(t, completed.err)
			_, err := io.ReadAll(completed.response.Body)
			require.NoError(t, err)
			require.NoError(t, completed.response.Body.Close())
			require.NoError(t, requests[completed.index].session.Settle(15))
		}
		assert.EqualValues(t, concurrency, f.sends.Load()-before)
	})
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("native_stream_%t_root_locks_do_not_block", stream), func(t *testing.T) {
			c, info, session, body := f.session(t, fmt.Sprintf("funded-service-success-%t", stream), stream, "synthetic")
			root := f.admin.Begin()
			require.NoError(t, root.Error)
			t.Cleanup(func() { _ = root.Rollback().Error })
			require.NoError(t, root.Exec("SELECT id FROM public.users WHERE id=? FOR UPDATE", f.user.Id).Error)
			require.NoError(t, root.Exec("SELECT id FROM public.tokens WHERE id=? FOR UPDATE", f.token.Id).Error)
			response, err := f.send(t, c, info, body)
			require.NoError(t, err)
			_, err = io.ReadAll(response.Body)
			require.NoError(t, err)
			require.NoError(t, response.Body.Close())
			accounted, err := settleObservedTextBilling(c, info, 15, true)
			require.True(t, accounted, "ordinary asynchronous counters must be suppressed")
			require.NoError(t, err)
			require.NoError(t, session.Settle(15))
			require.Error(t, session.Settle(16))
			before := f.sends.Load()
			_, err = f.send(t, c, info, body)
			require.Error(t, err)
			require.Equal(t, before, f.sends.Load(), "a terminal owner cannot send another HTTP attempt")
			walletLocks, tokenLocks := session.fundedLane.locks.Counts()
			assert.Zero(t, walletLocks)
			assert.Zero(t, tokenLocks)
			require.NoError(t, root.Rollback().Error)
			var outbox []model.BillingProjectionEvent
			require.NoError(t, f.admin.Where("request_id=?", info.RequestId).Find(&outbox).Error)
			require.Len(t, outbox, 1)
			assert.Equal(t, fundedLaneSource, outbox[0].Source)
			assert.EqualValues(t, 15, outbox[0].ActualQuota)
		})
	}
	t.Run("recorded_original_usage_recovers_without_dispatch_or_double_count", func(t *testing.T) {
		c, info, session, body := f.session(t, "funded-service-recovery", false, "synthetic")
		response, err := f.send(t, c, info, body)
		require.NoError(t, err)
		_, err = io.ReadAll(response.Body)
		require.NoError(t, err)
		require.NoError(t, response.Body.Close())
		require.Error(t, session.Settle(16), "a downstream amount cannot replace the native frozen quote")
		owner, err := f.service.runtime.Lookup(t.Context(), session.fundedLane.owner)
		require.NoError(t, err)
		assert.Equal(t, "lane_observed_v1", owner.State)
		assert.Equal(t, 15, owner.Actual)
		before := f.sends.Load()
		settled, err := f.service.runtime.RecoverSettlement(t.Context(), owner.Owner)
		require.NoError(t, err)
		require.True(t, settled.Committed)
		require.NoError(t, session.Settle(15))
		assert.Equal(t, before, f.sends.Load())
		var events int64
		require.NoError(t, f.admin.Model(&model.BillingProjectionEvent{}).Where("request_id=?", info.RequestId).Count(&events).Error)
		assert.EqualValues(t, 1, events)
	})
	t.Run("before_dispatch_cancel_is_idempotent", func(t *testing.T) {
		c, _, session, body := f.session(t, "funded-service-before-cancel", false, "synthetic")
		session.mu.Lock()
		err := session.prepareFundedLaneOwnerLocked(t.Context(), body)
		session.mu.Unlock()
		require.NoError(t, err)
		session.Refund(c)
		require.True(t, session.refunded)
		session.Refund(c)
		owner, err := f.service.runtime.Lookup(t.Context(), session.fundedLane.owner)
		require.NoError(t, err)
		assert.Equal(t, "lane_refunded_v1", owner.State)
	})
	var unresolvedLane string
	t.Run("partial_stream_preserves_dispatched_hold", func(t *testing.T) {
		c, info, session, body := f.session(t, "funded-service-partial", true, "partial")
		response, err := f.send(t, c, info, body)
		require.NoError(t, err)
		_, err = io.ReadAll(response.Body)
		require.NoError(t, err)
		require.NoError(t, response.Body.Close())
		require.Error(t, session.Settle(15))
		session.Refund(c)
		assert.False(t, session.refunded)
		owner, err := f.service.runtime.Lookup(t.Context(), session.fundedLane.owner)
		require.NoError(t, err)
		assert.Equal(t, "lane_dispatched_v1", owner.State)
		assert.Equal(t, 50, owner.Owner.Reserved)
		unresolvedLane = owner.Owner.LaneID
		grant := f.grants[0]
		if grant.LaneID != owner.Owner.LaneID {
			grant = f.grants[1]
		}
		_, err = f.service.runtime.StopGrant(t.Context(), grant)
		require.NoError(t, err)
		_, err = f.service.runtime.CloseGrant(t.Context(), grant, "close-"+grant.LaneID, "fund-"+grant.LaneID)
		require.Error(t, err, "drain cannot return unresolved dispatched principal")
	})
	var user model.User
	var token model.Token
	require.NoError(t, f.admin.First(&user, f.user.Id).Error)
	require.NoError(t, f.admin.First(&token, f.token.Id).Error)
	assert.Zero(t, user.QuotaPaid, "escrow allocation is not a second request debit")
	assert.Zero(t, user.UsedQuota, "funded requests use their immutable lane statistics")
	assert.Zero(t, user.RequestCount)
	assert.Zero(t, token.RemainQuota)
	assert.Equal(t, 7, token.UsedQuota)
	assert.Equal(t, common.TokenStatusEnabled, token.Status)
	t.Run("closed_original_inventory_returns_once", func(t *testing.T) {
		for _, grant := range f.grants {
			if grant.LaneID == unresolvedLane {
				continue
			}
			_, err := f.service.runtime.StopGrant(t.Context(), grant)
			require.NoError(t, err)
			receipt, err := f.service.runtime.CloseGrant(t.Context(), grant, "close-"+grant.LaneID, "fund-"+grant.LaneID)
			require.NoError(t, err)
			require.True(t, receipt.Committed)
			assert.Equal(t, 500, receipt.ReturnedQuota+receipt.SpentQuota)
			replay, err := f.service.runtime.CloseGrant(t.Context(), grant, "close-"+grant.LaneID, "fund-"+grant.LaneID)
			require.NoError(t, err)
			assert.True(t, replay.Replayed)
			require.NoError(t, f.admin.First(&user, f.user.Id).Error)
			require.NoError(t, f.admin.First(&token, f.token.Id).Error)
			assert.Equal(t, receipt.ReturnedQuota, user.QuotaPaid)
			assert.Equal(t, receipt.ReturnedQuota, token.RemainQuota)
			assert.Zero(t, user.UsedQuota)
			assert.Equal(t, 7, token.UsedQuota)
		}
	})
}
