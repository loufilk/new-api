//go:build newapi_billing_exact_hold_rehearsal && newapi_scoped_auth_rehearsal

package billingrecovery

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	scopedAuthOptIn    = "TEST_SCOPED_AUTH_OPT_IN"
	scopedAuthChild    = "TEST_SCOPED_AUTH_CHILD"
	scopedAuthMode     = "isolated-temp-pg18.6-auth-only"
	scopedAuthSelector = "^TestScopedAuthenticatedIngressPostgres$"
	scopedAuthWire     = `{"model":"synthetic-auth-model","messages":[{"role":"user","content":"fixture"}],"max_tokens":8}`
	// Deliberately synthetic; actual TokenAuth splits hyphen-delimited inputs.
	scopedAuthKeyA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	scopedAuthKeyB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// This partial vertical fixture reaches the actual TokenAuth/rate-limit chain,
// not SetupContextForToken or KeyDiagnosticTokenAuth. It deliberately ends before
// Distribute, any hold, or any transport. There is no claim of scoped settlement.
func TestScopedAuthenticatedIngressPostgres(t *testing.T) {
	if os.Getenv(scopedAuthOptIn) != scopedAuthMode {
		t.Skip("requires explicit isolated scoped-auth fixture opt-in")
	}
	if os.Getenv("TEST_EXACT_HOLD_FIXTURE_OPT_IN") != "isolated-temp-pg18.6" || os.Getenv("TEST_EXACT_HOLD_POSTGRES_DSN") == "" {
		t.Fatal("missing separately provisioned isolated PostgreSQL fixture")
	}
	if os.Getenv(scopedAuthChild) == "1" {
		if flag.Lookup("test.run").Value.String() != scopedAuthSelector || flag.Lookup("test.count").Value.String() != "1" {
			t.Fatal("isolated scoped-auth child requires the exact test selector and single run")
		}
		for _, entry := range os.Environ() {
			name, _, _ := strings.Cut(entry, "=")
			switch name {
			case scopedAuthOptIn, scopedAuthChild, "TEST_EXACT_HOLD_FIXTURE_OPT_IN", "TEST_EXACT_HOLD_POSTGRES_DSN":
			default:
				t.Fatal("isolated scoped-auth child received an unscreened environment")
			}
		}
		verifyScopedAuthenticatedIngress(t)
		fmt.Println("scoped_auth_pg_verified")
		return
	}
	if os.Getenv(scopedAuthChild) != "" {
		t.Fatal("invalid scoped-auth child marker")
	}
	executable, err := os.Executable()
	exactSetupMust(t, "locate scoped-auth binary", err)
	ctx, cancel := context.WithTimeout(t.Context(), 24*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run="+scopedAuthSelector, "-test.count=1", "-test.parallel=1", "-test.timeout=20s")
	cmd.Env = []string{scopedAuthOptIn + "=" + scopedAuthMode, scopedAuthChild + "=1", "TEST_EXACT_HOLD_FIXTURE_OPT_IN=isolated-temp-pg18.6", "TEST_EXACT_HOLD_POSTGRES_DSN=" + os.Getenv("TEST_EXACT_HOLD_POSTGRES_DSN")}
	output, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "scoped_auth_pg_verified\n") {
		// Child output may contain database driver diagnostics; never publish it.
		t.Fatal("isolated scoped-auth child failed or did not produce its completion marker")
	}
}

func verifyScopedAuthenticatedIngress(t *testing.T) {
	t.Helper()
	conn, db := openExactSetupFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	// openExactSetupFixture has already verified an otherwise empty dedicated
	// PG18.6 database, restricted login, pinned session and pg_temp search path.
	// These extensions are session-local; no application migration is called.
	for _, ddl := range []string{
		`ALTER TABLE pg_temp.users ADD COLUMN username text NOT NULL DEFAULT 'fixture', ADD COLUMN status integer NOT NULL DEFAULT 1,
		 ADD COLUMN role integer NOT NULL DEFAULT 1, ADD COLUMN "group" text NOT NULL DEFAULT 'default', ADD COLUMN auth_version bigint NOT NULL DEFAULT 1,
		 ADD COLUMN cache_revision bigint NOT NULL DEFAULT 1, ADD COLUMN email text NOT NULL DEFAULT '', ADD COLUMN setting text NOT NULL DEFAULT '',
		 ADD COLUMN access_token_created_at bigint, ADD COLUMN display_name text NOT NULL DEFAULT '', ADD COLUMN email_verified_address text NOT NULL DEFAULT '',
		 ADD COLUMN email_verification_version bigint NOT NULL DEFAULT 0, ADD COLUMN email_verified_at bigint NOT NULL DEFAULT 0,
		 ADD COLUMN github_id text NOT NULL DEFAULT '', ADD COLUMN discord_id text NOT NULL DEFAULT '', ADD COLUMN oidc_id text NOT NULL DEFAULT '',
		 ADD COLUMN google_id text NOT NULL DEFAULT '', ADD COLUMN wechat_id text NOT NULL DEFAULT '', ADD COLUMN telegram_id text NOT NULL DEFAULT '',
		 ADD COLUMN aff_code text NOT NULL DEFAULT '', ADD COLUMN aff_count bigint NOT NULL DEFAULT 0, ADD COLUMN aff_quota bigint NOT NULL DEFAULT 0,
		 ADD COLUMN aff_history bigint NOT NULL DEFAULT 0, ADD COLUMN inviter_id bigint NOT NULL DEFAULT 0, ADD COLUMN linux_do_id text NOT NULL DEFAULT '',
		 ADD COLUMN remark text NOT NULL DEFAULT '', ADD COLUMN stripe_customer text NOT NULL DEFAULT '', ADD COLUMN created_at bigint NOT NULL DEFAULT 0,
		 ADD COLUMN last_login_at bigint NOT NULL DEFAULT 0`,
		`ALTER TABLE pg_temp.tokens ADD COLUMN cache_revision bigint NOT NULL DEFAULT 1, ADD COLUMN name text NOT NULL DEFAULT 'fixture',
		 ADD COLUMN "group" text NOT NULL DEFAULT '', ADD COLUMN allow_ips text NOT NULL DEFAULT '', ADD COLUMN model_limits_enabled boolean NOT NULL DEFAULT true,
		 ADD COLUMN model_limits text NOT NULL DEFAULT 'synthetic-auth-model'`,
		`CREATE TEMP TABLE options (key text PRIMARY KEY, value text NOT NULL)`,
		`CREATE TEMP TABLE user_call_interceptions (user_id bigint PRIMARY KEY, enabled boolean NOT NULL, reply text NOT NULL, revision bigint NOT NULL, updated_at bigint NOT NULL, updated_by bigint NOT NULL)`,
	} {
		_, err := conn.ExecContext(ctx, ddl)
		exactSetupMust(t, "extend session-local auth fixture tables", err)
	}
	for _, seed := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO pg_temp.users(id,quota,quota_paid,quota_bonus,quota_reward,used_quota,request_count,status,role) VALUES ($1,400,400,0,0,7,2,$3,$4),($2,400,400,0,0,7,2,$3,$4)`, []any{exactSetupUser, exactSetupUser + 100, common.UserStatusEnabled, common.RoleCommonUser}},
		{`INSERT INTO pg_temp.channels(id,used_quota) VALUES ($1,9)`, []any{exactSetupChannel}},
		{`INSERT INTO pg_temp.tokens(id,user_id,"key",status,expired_time,remain_quota,used_quota,accessed_time,unlimited_quota,allow_ips)
		 VALUES ($1,$2,$3,$4,-1,150,11,0,false,'127.0.0.1'),($5,$6,$7,$4,-1,180,17,0,false,'127.0.0.1')`, []any{exactSetupFirstKey, exactSetupUser, scopedAuthKeyA, common.TokenStatusEnabled, exactSetupSecondKey, exactSetupUser + 100, scopedAuthKeyB}},
		{`INSERT INTO pg_temp.options(key,value) VALUES ('GroupConfigVersion','1')`, nil},
	} {
		_, err := conn.ExecContext(ctx, seed.query, seed.args...)
		exactSetupMust(t, "seed isolated auth-only rows", err)
	}
	common.MemoryCacheEnabled = false
	common.DebugEnabled = false
	exactSetupMust(t, "initialize embedded locale", i18n.Init())
	exactSetupMust(t, "strictly initialize actual fixture options", model.InitOptionMapStrict())
	setting.ModelRequestRateLimitEnabled = true
	setting.ModelRequestRateLimitDurationMinutes = 1
	setting.ModelRequestRateLimitCount = 1
	setting.ModelRequestRateLimitSuccessCount = 0
	exactSetupMust(t, "clear synthetic group rate overrides", setting.UpdateModelRequestRateLimitGroupByJSONString("{}"))
	before := scopedAuthFinancialSnapshot(t, ctx, db)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	exactSetupMust(t, "disable proxy header trust for synthetic ingress", router.SetTrustedProxies(nil))
	passed := 0
	router.POST("/v1/chat/completions", middleware.RequestId(), middleware.TokenAuth(), middleware.ModelRequestRateLimit(), func(c *gin.Context) {
		passed++
		uid, kid := c.GetInt("id"), c.GetInt("token_id")
		if !((uid == exactSetupUser && kid == exactSetupFirstKey) || (uid == exactSetupUser+100 && kid == exactSetupSecondKey)) ||
			c.GetBool("token_unlimited_quota") || c.GetInt("token_quota") <= 0 || !c.GetBool("token_model_limit_enabled") ||
			common.GetContextKeyString(c, constant.ContextKeyUsingGroup) != "default" || c.GetString(common.RequestIdKey) == "" {
			t.Fatal("actual authentication did not preserve finite identity and scope")
		}
		version, ok := c.Get(model.GroupConfigVersionContextKey)
		if !ok || version != int64(1) {
			t.Fatal("missing actual group configuration fence")
		}
		body, err := io.ReadAll(io.LimitReader(c.Request.Body, int64(len(scopedAuthWire)+1)))
		if err != nil || string(body) != scopedAuthWire {
			t.Fatal("auth-only chain changed the fixed request")
		}
		// No callback, quote, mint, hold, Distribute or provider is reachable here.
		c.Status(http.StatusNoContent)
	})
	perform := func(key, ip string, want int) {
		request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(scopedAuthWire)).WithContext(ctx)
		request.RemoteAddr = ip + ":40000"
		request.Header.Set("Content-Type", "application/json")
		if key != "" {
			request.Header.Set("Authorization", "Bearer sk-"+key)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != want {
			t.Fatalf("scoped-auth response status %d; expected %d; body omitted", response.Code, want)
		}
		if strings.Contains(response.Body.String(), scopedAuthKeyA) || strings.Contains(response.Body.String(), scopedAuthKeyB) {
			t.Fatal("auth response exposed a synthetic credential")
		}
	}
	perform("", "127.0.0.1", http.StatusUnauthorized)
	perform(scopedAuthKeyA, "192.0.2.8", http.StatusForbidden)
	_, err := conn.ExecContext(ctx, `UPDATE pg_temp.tokens SET status=$1 WHERE id=$2`, common.TokenStatusDisabled, exactSetupFirstKey)
	exactSetupMust(t, "disable fixture Key", err)
	perform(scopedAuthKeyA, "127.0.0.1", http.StatusUnauthorized)
	_, err = conn.ExecContext(ctx, `UPDATE pg_temp.tokens SET status=$1 WHERE id=$2`, common.TokenStatusEnabled, exactSetupFirstKey)
	exactSetupMust(t, "restore fixture Key", err)
	_, err = conn.ExecContext(ctx, `UPDATE pg_temp.users SET status=$1 WHERE id=$2`, common.UserStatusDisabled, exactSetupUser)
	exactSetupMust(t, "disable fixture user", err)
	perform(scopedAuthKeyA, "127.0.0.1", http.StatusForbidden)
	_, err = conn.ExecContext(ctx, `UPDATE pg_temp.users SET status=$1 WHERE id=$2`, common.UserStatusEnabled, exactSetupUser)
	exactSetupMust(t, "restore fixture user", err)
	perform(scopedAuthKeyA, "127.0.0.1", http.StatusNoContent)
	perform(scopedAuthKeyA, "127.0.0.1", http.StatusTooManyRequests)
	perform(scopedAuthKeyB, "127.0.0.1", http.StatusNoContent)
	if passed != 2 || before != scopedAuthFinancialSnapshot(t, ctx, db) {
		t.Fatal("auth/rate-limit gates changed funding or admitted an unexpected request")
	}
}

type scopedAuthBalances struct {
	Wallet, Paid, Bonus, Reward, UserUsed, Requests                         int64
	KeyRemaining, KeyUsed, OwnerRows, OperationRows, LedgerRows, OutboxRows int64
}

func scopedAuthFinancialSnapshot(t *testing.T, ctx context.Context, db *gorm.DB) scopedAuthBalances {
	t.Helper()
	var s scopedAuthBalances
	err := db.WithContext(ctx).Raw(`SELECT
	 (SELECT sum(quota) FROM pg_temp.users) AS wallet,
	 (SELECT sum(quota_paid) FROM pg_temp.users) AS paid,
	 (SELECT sum(quota_bonus) FROM pg_temp.users) AS bonus,
	 (SELECT sum(quota_reward) FROM pg_temp.users) AS reward,
	 (SELECT sum(used_quota) FROM pg_temp.users) AS user_used,
	 (SELECT sum(request_count) FROM pg_temp.users) AS requests,
	 (SELECT sum(remain_quota) FROM pg_temp.tokens) AS key_remaining,
	 (SELECT sum(used_quota) FROM pg_temp.tokens) AS key_used,
	 (SELECT count(*) FROM pg_temp.billing_finalizations) AS owner_rows,
	 (SELECT count(*) FROM pg_temp.balance_ledger_operations) AS operation_rows,
	 (SELECT count(*) FROM pg_temp.balance_ledger) AS ledger_rows,
	 (SELECT count(*) FROM pg_temp.billing_projection_events) AS outbox_rows`).Scan(&s).Error
	exactSetupMust(t, "read auth-only financial invariants", err)
	return s
}
