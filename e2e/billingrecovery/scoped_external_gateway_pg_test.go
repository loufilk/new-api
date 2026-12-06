//go:build scoped_chat_original_pg_qa

package billingrecovery

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/internal/scopedchatmockqa"
	"github.com/QuantumNous/new-api/internal/scopedoriginalpgqa"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	walletmodule "github.com/QuantumNous/new-api/modules/chuanapi/wallet"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

const (
	scopedExternalOptIn = "TEST_SCOPED_CHAT_EXTERNAL_E2E"
	scopedExternalMode  = "same-request-original-wallet-isolated-pg18.6"
	scopedExternalChild = "TEST_SCOPED_CHAT_EXTERNAL_E2E_CHILD"
	scopedExternalOK    = "scoped_chat_external_e2e_verified"
	scopedExternalWrap  = "scoped_chat_external_e2e_wrapper_verified_v1"
	scopedExternalStage = "scoped_chat_external_e2e_stage="
)

var scopedExternalRequiredEnv = [...]string{
	scopedExternalOptIn, scopedoriginalpgqa.OptInEnvironment, "TEST_SCOPED_CHAT_RUNTIME_DSN",
	"TEST_SCOPED_CHAT_PG_SYSTEM_ID", "TEST_SCOPED_CHAT_PG_DATABASE_OID", "TEST_SCOPED_CHAT_PG_LOGIN_OID",
	"TEST_SCOPED_CHAT_PG_CONTROL_OWNER_OID", "TEST_SCOPED_CHAT_PG_GENERATION", "TEST_SCOPED_CHAT_PG_FENCE_NONCE",
}

var scopedExternalStages = [...]string{
	"child_selection", "guarded_writer_open", "independent_reader_pin", "prepare_seed_and_config",
	"baseline_readback", "negative_auth_and_ip", "matching_authenticated_request",
	"rate_limit_replay", "pending_wallet_and_usage", "ready_due_wait",
	"actual_service_recovery", "settled_wallet_and_usage", "second_service_pass",
	"zero_duplicate_readback",
}

// This is not a production route. The original model test also owns this
// exact selector, in a separate package/test binary and on a different fresh
// fixture. The external test adds actual auth, in-memory rate admission and
// the wallet-funded service recovery call to the same request ID, not a
// separate second synthetic settlement.
func TestScopedChatOriginalPGFreshHold(t *testing.T) {
	if os.Getenv(scopedExternalOptIn) == "" && os.Getenv(scopedExternalChild) == "" {
		t.Skip("requires explicit isolated same-request gateway opt-in")
	}
	if os.Getenv(scopedExternalOptIn) != scopedExternalMode || os.Getenv(scopedoriginalpgqa.OptInEnvironment) != scopedoriginalpgqa.OptInValue {
		t.Fatal("isolated scoped gateway fixture opt-in refused")
	}
	if !scopedExternalExactSelector() {
		t.Fatal("isolated scoped gateway fixture requires its exact test selector and explicit count=1")
	}
	for _, name := range scopedExternalRequiredEnv {
		if os.Getenv(name) == "" {
			t.Fatal("isolated scoped gateway fixture is missing an independently provisioned guard input")
		}
	}
	switch os.Getenv(scopedExternalChild) {
	case "1":
		for _, entry := range os.Environ() {
			name, _, _ := strings.Cut(entry, "=")
			allowed := name == scopedExternalChild
			for _, candidate := range scopedExternalRequiredEnv {
				allowed = allowed || name == candidate
			}
			if !allowed {
				t.Fatal("isolated scoped gateway child received an unscreened environment")
			}
		}
		verifyScopedExternalGateway(t)
		fmt.Println(scopedExternalOK)
	case "":
		runScopedExternalChild(t)
	default:
		t.Fatal("invalid isolated scoped gateway child marker")
	}
}

func scopedExternalExactSelector() bool {
	if !flag.Parsed() {
		return false
	}
	countExplicit := false
	flag.Visit(func(f *flag.Flag) { countExplicit = countExplicit || f.Name == "test.count" })
	return scopedoriginalpgqa.ExactSelectors(func(name string) (string, bool) {
		f := flag.Lookup(name)
		if f == nil {
			return "", false
		}
		return f.Value.String(), true
	}, countExplicit)
}

func runScopedExternalChild(t *testing.T) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal("cannot locate isolated scoped gateway test binary")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run="+scopedoriginalpgqa.ExactTest, "-test.count=1", "-test.parallel=1", "-test.timeout=45s")
	cmd.Env = []string{scopedExternalChild + "=1"}
	for _, name := range scopedExternalRequiredEnv {
		cmd.Env = append(cmd.Env, name+"="+os.Getenv(name))
	}
	var output scopedExternalChildOutput
	cmd.Stdout, cmd.Stderr = &output, &output
	err = cmd.Run()
	verified, stage := output.verified()
	if err != nil || !verified {
		// Never echo driver diagnostics, environment, request bodies or headers.
		t.Fatalf("isolated scoped gateway child not verified at stage %s", stage)
	}
	fmt.Println(scopedExternalWrap)
}

const scopedExternalCaptureLimit = 32 << 10

type scopedExternalChildOutput struct {
	text     strings.Builder
	overflow bool
}

func (o *scopedExternalChildOutput) verified() (bool, string) {
	markers := 0
	stage := "before_child_start"
	for rest := o.text.String(); rest != ""; {
		line, next, complete := strings.Cut(rest, "\n")
		if !complete {
			return false, stage // A trailing fragment might be a second marker.
		}
		rest = next
		if line == scopedExternalOK {
			markers++
		}
		for _, candidate := range scopedExternalStages {
			if line == scopedExternalStage+candidate {
				stage = candidate
			}
		}
	}
	// Once truncated, duplicate markers beyond the captured prefix cannot be
	// ruled out. Keep diagnostics bounded and refuse rather than assume.
	return !o.overflow && markers == 1, stage
}

func (o *scopedExternalChildOutput) Write(p []byte) (int, error) {
	capacity := scopedExternalCaptureLimit - o.text.Len()
	if len(p) > capacity {
		o.overflow = true
	}
	if capacity > 0 {
		_, _ = o.text.Write(p[:min(capacity, len(p))])
	}
	return len(p), nil
}

func TestScopedExternalChildMarkerCapture(t *testing.T) {
	marker := scopedExternalOK + "\n"
	knownStage := scopedExternalStage + scopedExternalStages[13] + "\n"
	for _, tc := range []struct {
		name, capture, stage string
		want                 bool
	}{
		{"verified", knownStage + marker + "PASS\n", scopedExternalStages[13], true},
		{"skipped", "PASS\n", "before_child_start", false},
		{"explicit duplicate", marker + marker, "before_child_start", false},
		{"missing terminator", scopedExternalOK, "before_child_start", false},
		{"partial after valid", marker + scopedExternalOK, "before_child_start", false},
		{"decorated", "prefix " + marker, "before_child_start", false},
		{"outer does not count", scopedExternalWrap + "\n", "before_child_start", false},
		{"stage allowlist", scopedExternalStage + "no_raw_diagnostics\n" + marker, "before_child_start", true},
		{"overflow", marker + strings.Repeat("x", scopedExternalCaptureLimit) + "\n" + marker, "before_child_start", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var child scopedExternalChildOutput
			for offset := 0; offset < len(tc.capture); offset += 7 {
				chunk := tc.capture[offset:min(offset+7, len(tc.capture))]
				if n, err := child.Write([]byte(chunk)); n != len(chunk) || err != nil {
					t.Fatal("capture writer did not consume output")
				}
			}
			ok, stage := child.verified()
			if ok != tc.want || stage != tc.stage || child.text.Len() > scopedExternalCaptureLimit {
				t.Fatal("unexpected bounded child proof or stage")
			}
		})
	}
}

func enterScopedExternalStage(index int) {
	fmt.Println(scopedExternalStage + scopedExternalStages[index])
}

func verifyScopedExternalGateway(t *testing.T) {
	t.Helper()
	enterScopedExternalStage(0)
	ctx, cancel := context.WithTimeout(t.Context(), 38*time.Second)
	defer cancel()
	enterScopedExternalStage(1)
	q, err := model.OpenScopedOriginalPGExternalQA(ctx)
	if err != nil {
		t.Fatal("dedicated original writer did not pass its independent preflight")
	}
	defer q.Close()

	enterScopedExternalStage(2)
	dbPool, err := model.DB.DB()
	if err != nil || dbPool == nil || dbPool.Stats().MaxOpenConnections != 2 || model.LOG_DB != model.DB || common.RDB != nil {
		t.Fatal("unexpected isolated runtime pool or externally initialized dependencies")
	}
	reader, err := dbPool.Conn(ctx)
	if err != nil {
		t.Fatal("could not pin the independent physical readback connection")
	}
	defer reader.Close()

	enterScopedExternalStage(3)
	if err := q.Prepare(); err != nil {
		t.Fatal("guarded fixture seed failed")
	}
	common.MemoryCacheEnabled = false
	common.DebugEnabled = false
	ratio_setting.InitRatioSettings()
	if i18n.Init() != nil || model.InitOptionMapStrict() != nil || !ratio_setting.ContainsGroupRatio(scopedchatmockqa.Group) {
		t.Fatal("strict seeded group/options and embedded messages are not usable")
	}
	setting.ModelRequestRateLimitEnabled = true
	setting.ModelRequestRateLimitDurationMinutes = 1
	setting.ModelRequestRateLimitCount = 1
	setting.ModelRequestRateLimitSuccessCount = 0
	if setting.UpdateModelRequestRateLimitGroupByJSONString("{}") != nil {
		t.Fatal("could not select the fixed local rate admission policy")
	}
	registry := moneyport.NewFactoryRegistry()
	if walletmodule.RegisterRuntime() != nil || service.RegisterHostFundingFactories(registry) != nil ||
		walletmodule.RegisterFundingFactory(registry) != nil || service.ConfigureFundingFactoryRegistry(registry) != nil {
		t.Fatal("real wallet/host funding registration failed")
	}
	userID, keyID := q.FixtureIDs()
	if userID <= 0 || keyID <= 0 {
		t.Fatal("guarded fixture did not supply synthetic IDs")
	}

	enterScopedExternalStage(4)
	baseline := readScopedExternalSnapshot(t, ctx, reader, "", "", userID, keyID)
	if !baseline.isInitial() || q.MockRequests() != 0 {
		t.Fatal("synthetic wallet/Key and ledger are not in their exact initial state")
	}
	request, err := q.Request(ctx)
	if err != nil || request == nil {
		t.Fatal("model did not issue the single immutable synthetic ingress")
	}
	bearer := request.Header.Get("Authorization")
	rawKey, hasKey := strings.CutPrefix(bearer, "Bearer sk-")
	if !hasKey || len(rawKey) != 64 {
		t.Fatal("synthetic fixture supplied an invalid bearer")
	}
	fingerprint := model.BillingTokenFingerprint(rawKey)

	gin.SetMode(gin.TestMode)
	handler := gin.New()
	if handler.SetTrustedProxies(nil) != nil {
		t.Fatal("failed to disable forwarded client-IP trust")
	}
	admitted, unexpected := 0, false
	expectOwnedRequest := false
	var handlerID string
	handler.POST("/v1/chat/completions", middleware.RequestId(), middleware.TokenAuth(), middleware.ModelRequestRateLimit(), func(c *gin.Context) {
		if !expectOwnedRequest {
			unexpected = true
			c.AbortWithStatus(http.StatusInternalServerError)
			return
		}
		admitted++
		handlerID = c.GetString(common.RequestIdKey)
		if q.Observe(c) != nil {
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return
		}
		c.Status(http.StatusNoContent)
	})
	serve := func(in *http.Request, code int) string {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, in)
		id := rec.Header().Get(common.RequestIdKey)
		if rec.Code != code || id == "" || strings.Contains(rec.Body.String(), rawKey) {
			t.Fatalf("scoped gateway status %d (expected %d), missing ID or unsafe response; body omitted", rec.Code, code)
		}
		return id
	}
	makeRejectedRequest := func(auth, remote string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(scopedchatmockqa.Wire)).WithContext(ctx)
		r.RemoteAddr = remote
		r.Header.Set("Content-Type", "application/json")
		if auth != "" {
			r.Header.Set("Authorization", auth)
		}
		return r
	}
	enterScopedExternalStage(5)
	noKeyID := serve(makeRejectedRequest("", "127.0.0.1:40100"), http.StatusUnauthorized)
	wrongIPID := serve(makeRejectedRequest(bearer, "192.0.2.8:40101"), http.StatusForbidden)
	if admitted != 0 || unexpected || q.RequestID() != "" || q.MockRequests() != 0 ||
		baseline != readScopedExternalSnapshot(t, ctx, reader, "", "", userID, keyID) {
		t.Fatal("a blocked request reached the scoped handler or created accounting")
	}

	enterScopedExternalStage(6)
	expectOwnedRequest = true
	requestID := serve(request, http.StatusNoContent)
	expectOwnedRequest = false
	if requestID != handlerID || requestID != q.RequestID() || admitted != 1 || q.MockRequests() != 1 || requestID == noKeyID || requestID == wrongIPID || noKeyID == wrongIPID {
		t.Fatal("ingress, handler and committed one-shot mock did not preserve one unique request identity")
	}

	enterScopedExternalStage(7)
	throttledID := serve(makeRejectedRequest(bearer, "127.0.0.1:40102"), http.StatusTooManyRequests)
	if admitted != 1 || unexpected || requestID == throttledID || noKeyID == throttledID || wrongIPID == throttledID {
		t.Fatal("actual rate limit failed to keep the second request out of the accounting handler")
	}

	enterScopedExternalStage(8)
	pending := readScopedExternalSnapshot(t, ctx, reader, requestID, fingerprint, userID, keyID)
	if pending.PID != baseline.PID || !pending.isPending() || q.MockRequests() != 1 {
		t.Fatal("original hold, fixed wire usage, observation and recovery intent did not match")
	}

	enterScopedExternalStage(9)
	// Never change next_retry_at, install a fake clock, or invoke the model
	// settle callback directly. Wait for the original, persisted due time.
	wait := time.Until(time.Unix(pending.NextRetryAt, 0))
	if wait <= 0 || wait > 10*time.Second {
		t.Fatal("original pending recovery did not publish its bounded future due time")
	}
	timer := time.NewTimer(wait + 100*time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		t.Fatal("context ended while waiting for the original settlement due time")
	case <-timer.C:
	}

	enterScopedExternalStage(10)
	processed, err := service.RecoverBillingSettlements(ctx, 1)
	if err != nil || processed != 1 {
		t.Fatal("real service worker did not select exactly one existing due owner")
	}

	enterScopedExternalStage(11)
	settled := readScopedExternalSnapshot(t, ctx, reader, requestID, fingerprint, userID, keyID)
	if !settled.isSettledFrom(pending) || q.MockRequests() != 1 {
		t.Fatal("worker selection did not produce the original wallet, Key and usage settlement")
	}

	enterScopedExternalStage(12)
	processed, err = service.RecoverBillingSettlements(ctx, 1)
	if err != nil || processed != 0 {
		t.Fatal("repeated service scan found unexpected terminal work")
	}

	enterScopedExternalStage(13)
	if settled != readScopedExternalSnapshot(t, ctx, reader, requestID, fingerprint, userID, keyID) ||
		q.RequestID() != requestID || q.MockRequests() != 1 {
		t.Fatal("second service pass changed wallet, usage, ledger, terminal identity or mock send count")
	}
}
