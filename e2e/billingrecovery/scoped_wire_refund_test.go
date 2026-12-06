//go:build newapi_billing_exact_hold_rehearsal && newapi_billing_scoped_wire_refund_rehearsal

package billingrecovery

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modules/chuanapi/wallet"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const (
	scopedWireOptIn = "TEST_SCOPED_WIRE_REFUND_OPT_IN"
	scopedWireDSN   = "TEST_SCOPED_WIRE_REFUND_POSTGRES_DSN"
	scopedWireChild = "NEWAPI_SCOPED_WIRE_REFUND_CHILD"
	scopedWireMode  = "isolated-temp-pg18.6"
	scopedWirePath  = "/v1/chat/completions"
	scopedWirePlain = `{"model":"synthetic-wire-model","messages":[{"role":"user","content":"fixture text"}],"max_tokens":20}`
	scopedWireKey   = "synthetic-scoped-wire-original-key"
	scopedWireOther = "synthetic-scoped-wire-comparison-key"
)

func TestScopedWireRefundAgainstSyntheticPostgres(t *testing.T) {
	if os.Getenv(scopedWireOptIn) != scopedWireMode {
		t.Skip("requires explicit scoped-wire refund rehearsal opt-in")
	}
	cases := [...]struct{ field, value string }{
		{"functions", `[{"name":"synthetic_only"}]`},
		{"function_call", `{"name":"synthetic_only"}`},
		{"search_parameters", `{"mode":"on"}`},
		{"enable_search", `true`},
		{"search_options", `{"forced_search":true}`},
		{"extra_body", `{"vendor":{"fee":"synthetic_only"}}`},
	}
	if selected, child := os.LookupEnv(scopedWireChild); child {
		for _, entry := range os.Environ() {
			name, _, _ := strings.Cut(entry, "=")
			switch name {
			case scopedWireOptIn, scopedWireChild, "TEST_EXACT_HOLD_FIXTURE_OPT_IN", "TEST_EXACT_HOLD_POSTGRES_DSN":
			default:
				t.Fatal("isolated scoped-wire child received an unscreened environment")
			}
		}
		for _, tc := range cases {
			if tc.field == selected {
				// Do not let a skipped inner PG fixture count as evidence.
				require.Equal(t, scopedWireMode, os.Getenv("TEST_EXACT_HOLD_FIXTURE_OPT_IN"))
				require.True(t, os.Getenv("TEST_EXACT_HOLD_POSTGRES_DSN") != "", "missing scoped fixture connection input")
				verifyScopedWireRefund(t, tc.field, tc.value)
				fmt.Println("scoped_wire_refund_verified:" + tc.field)
				return
			}
		}
		t.Fatal("unknown scoped-wire fixture case")
	}
	dsn := os.Getenv(scopedWireDSN)
	require.True(t, dsn != "", "missing scoped fixture connection input")
	executable, err := os.Executable()
	exactSetupMust(t, "resolve isolated test binary", err)

	for _, tc := range cases {
		t.Run(tc.field, func(t *testing.T) {
			// Funding registration and the optional refund drain are one-time
			// owners. No neighboring test can share this process's PG session,
			// global settings, HTTP client or drain. No shell or inherited stdin.
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, executable, "-test.run=^TestScopedWireRefundAgainstSyntheticPostgres$", "-test.timeout=20s")
			cmd.Env = []string{
				scopedWireOptIn + "=" + scopedWireMode,
				scopedWireChild + "=" + tc.field,
				"TEST_EXACT_HOLD_FIXTURE_OPT_IN=" + scopedWireMode,
				"TEST_EXACT_HOLD_POSTGRES_DSN=" + dsn,
			} // allowlist: no SQL, Redis, PG, proxy, or service configuration inherited
			cmd.WaitDelay = time.Second
			var output bytes.Buffer
			cmd.Stdout = &output
			// Raw child output is deliberately not forwarded (including when an
			// underlying database driver reports connection input).
			if err := cmd.Run(); err != nil {
				var exitErr *exec.ExitError
				if errors.As(err, &exitErr) {
					t.Fatalf("isolated scoped-wire child failed (exit %d); raw output withheld", exitErr.ExitCode())
				}
				t.Fatal("isolated scoped-wire child could not complete; raw output withheld")
			}
			require.True(t, strings.Contains(output.String(), "scoped_wire_refund_verified:"+tc.field+"\n"),
				"child exited without completing the real PG proof")
		})
	}
}

// Keep the actual transport observable and unable to contact anything except
// this test's exact literal loopback endpoint.
type scopedWireTransport struct {
	target string
	base   http.RoundTripper
	calls  atomic.Int32
}

func (s *scopedWireTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	s.calls.Add(1)
	if req.URL.Scheme != "http" || req.URL.Host != s.target || req.URL.Path != scopedWirePath {
		return nil, errors.New("scoped-wire fixture forbids network access outside its loopback mock")
	}
	return s.base.RoundTrip(req)
}

func verifyScopedWireRefund(t *testing.T, field, value string) {
	t.Helper()
	conn, db := openExactSetupFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	// Pin known inputs rather than borrowing server startup flags. Redis is
	// disabled by the shared fixture; it is not a source of finality here.
	require.Nil(t, service.GetHttpClient(), "fixture cannot replace an initialized service transport")
	registry := moneyport.NewFactoryRegistry()
	exactSetupMust(t, "register real wallet funding", wallet.RegisterFundingFactory(registry))
	exactSetupMust(t, "install real wallet funding", service.ConfigureFundingFactoryRegistry(registry))
	constant.CountToken = true
	quota := operation_setting.GetQuotaSetting()
	quota.OutputReserveMode, quota.PreConsumeMultiplier = "off", 1
	exactSetupMust(t, "configure scoped synthetic owner",
		service.ConfigureTextOutputReservationTargets(fmt.Sprintf("%d:chat", exactSetupUser)))

	drain, err := service.InstallImmediateBillingRefundDrain()
	exactSetupMust(t, "install isolated immediate refund drain", err)
	joined := false
	t.Cleanup(func() {
		if joined {
			return
		}
		// Cleanup is LIFO: join before the shared fixture restores its DB
		// handle and closes the pinned session. A stuck callback cannot be
		// declared joined. This child owns no state outside the fixture.
		drainCtx, stop := context.WithTimeout(context.Background(), 8*time.Second)
		defer stop()
		if drain.Drain(drainCtx) != nil {
			fmt.Fprintln(os.Stderr, "isolated scoped-wire child could not join its refund worker")
			os.Exit(2)
		}
	})

	var hits atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(mock.Close)
	addr, err := url.Parse(mock.URL)
	exactSetupMust(t, "parse test-owned mock origin", err)
	require.True(t, addr != nil && addr.Scheme == "http" && net.ParseIP(addr.Hostname()).IsLoopback())
	baseTransport := &http.Transport{} // no environment proxy or custom DNS
	t.Cleanup(baseTransport.CloseIdleConnections)
	mockTransport := &scopedWireTransport{target: addr.Host, base: baseTransport}
	oldHTTP := http.DefaultClient
	http.DefaultClient = &http.Client{Transport: mockTransport, Timeout: 2 * time.Second}
	t.Cleanup(func() { http.DefaultClient = oldHTTP })

	const amount = 23 // 3 synthetic input + explicit 20 output, both ratio 1
	requestID := "synthetic-wire-reject-" + field
	_, err = conn.ExecContext(ctx, `INSERT INTO users (id,quota,quota_paid,quota_bonus,quota_reward,used_quota,request_count)
		VALUES ($1,400,400,0,0,7,2)`, exactSetupUser)
	exactSetupMust(t, "seed synthetic wallet", err)
	_, err = conn.ExecContext(ctx, `INSERT INTO channels (id,used_quota) VALUES ($1,9)`, exactSetupChannel)
	exactSetupMust(t, "seed synthetic channel counter", err)
	_, err = conn.ExecContext(ctx, `INSERT INTO tokens(id,user_id,"key",status,expired_time,remain_quota,used_quota,accessed_time,unlimited_quota)
		VALUES ($1,$2,$3,$4,-1,150,11,0,false),($5,$2,$6,$4,-1,180,17,0,false)`,
		exactSetupFirstKey, exactSetupUser, scopedWireKey, common.TokenStatusEnabled, exactSetupSecondKey, scopedWireOther)
	exactSetupMust(t, "seed original finite Key and comparison Key", err)
	opening := exactSetupAmounts{wallet: 400, paid: 400, userUsed: 7, requests: 2, channelUsed: 9, firstRemain: 150, firstUsed: 11, secondRemain: 180, secondUsed: 17}
	require.Equal(t, opening, exactSetupSnapshot(t, ctx, conn))

	body := strings.TrimSuffix(scopedWirePlain, "}") + `,"` + field + `":` + value + "}"
	var parsed dto.GeneralOpenAIRequest
	require.NoError(t, common.Unmarshal([]byte(body), &parsed))
	wire, err := common.Marshal(&parsed)
	require.NoError(t, err)
	var fields map[string]common.RawMessage
	require.NoError(t, common.Unmarshal(wire, &fields))
	require.Contains(t, fields, field, "synthetic native OpenAI DTO must preserve the selected wire field")

	in := httptest.NewRequest(http.MethodPost, scopedWirePath, strings.NewReader(body)).WithContext(ctx)
	recorder := httptest.NewRecorder()
	router := gin.New()
	router.POST(scopedWirePath, func(c *gin.Context) {
		info := &relaycommon.RelayInfo{
			Request: &parsed, RequestId: requestID, RelayFormat: types.RelayFormatOpenAI,
			RelayMode: relayconstant.RelayModeChatCompletions, OriginModelName: parsed.Model,
			UserId: exactSetupUser, TokenId: exactSetupFirstKey, TokenKey: scopedWireKey,
			UserSetting: dto.UserSetting{BillingPreference: "wallet_only"},
			ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, ChannelId: exactSetupChannel},
			PriceData: hosttypes.PriceData{
				ModelRatio: 1, CompletionRatio: 1,
				GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1},
			},
		}
		// Match the authenticated owner and registered route. This fixture
		// exercises the guard and bookkeeping, not TokenAuth or route lookup.
		common.SetContextKey(c, constant.ContextKeyUserId, exactSetupUser)
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
		info.SetEstimatePromptTokens(3)

		// A no-billing transport control uses the same mock and production
		// dispatch function; zero arrivals below cannot be a disconnected mock.
		probeContext, _ := gin.CreateTestContext(httptest.NewRecorder())
		probeContext.Request = httptest.NewRequest(http.MethodPost, scopedWirePath, strings.NewReader(scopedWirePlain)).WithContext(ctx)
		probe, err := http.NewRequestWithContext(ctx, http.MethodPost, mock.URL+scopedWirePath, strings.NewReader(scopedWirePlain))
		require.NoError(t, err)
		probeResponse, probeErr := channel.DoRequest(probeContext, probe, info)
		exactSetupMust(t, "reach the synthetic mock with transport control", probeErr)
		require.NotNil(t, probeResponse)
		_ = probeResponse.Body.Close()
		require.Equal(t, http.StatusNoContent, probeResponse.StatusCode)
		require.EqualValues(t, 1, mockTransport.calls.Swap(0))
		require.EqualValues(t, 1, hits.Swap(0))

		require.Nil(t, service.PrepareTextOutputReservation(c, info, parsed.GetTokenCountMeta()))
		require.True(t, info.ForcePreConsume)
		require.Equal(t, amount, info.PriceData.QuotaToPreConsume)
		if apiErr := service.PreConsumeBilling(c, amount, info); apiErr != nil {
			t.Fatal("synthetic initial hold failed; raw billing error withheld")
		}
		require.Equal(t, amount, info.Billing.GetPreConsumedQuota())

		held := readScopedWireOwner(t, ctx, db, requestID)
		require.Equal(t, model.BillingHeld, held.State)
		require.Equal(t, exactSetupUser, held.UserID)
		require.Equal(t, moneyport.SourceWallet, held.Source)
		require.Equal(t, exactSetupFirstKey, held.TokenID)
		require.Equal(t, model.BillingTokenFingerprint(scopedWireKey), held.TokenFingerprint)
		require.Equal(t, []model.LedgerShare{{Account: model.AccountPaid, Amount: amount}}, held.Shares())
		require.Equal(t, amount, held.SourceHeld)
		require.Equal(t, amount, held.TokenHeld)
		require.Equal(t, amount, held.PreConsumed)
		heldSnapshot := opening
		heldSnapshot.wallet, heldSnapshot.paid = opening.wallet-amount, opening.paid-amount
		heldSnapshot.firstRemain, heldSnapshot.firstUsed = opening.firstRemain-amount, opening.firstUsed+amount
		heldSnapshot.walletOperations, heldSnapshot.ledgerRows, heldSnapshot.ownerRows = 1, 1, 1
		require.Equal(t, heldSnapshot, exactSetupSnapshot(t, ctx, conn))
		checkScopedWireLedger(t, ctx, db, requestID, opening.paid, amount, false)

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, mock.URL+scopedWirePath, bytes.NewReader(wire))
		require.NoError(t, err)
		resp, dispatchErr := channel.DoRequest(c, req, info)
		require.Nil(t, resp)
		var typed *types.NewAPIError
		require.True(t, errors.As(dispatchErr, &typed), "production dispatch did not return its typed reservation error")
		apiErr := types.NewOpenAIError(typed, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
		require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
		require.Equal(t, "output_reservation_unsupported", string(apiErr.GetErrorCode()))
		require.Equal(t, "unsupported_payload", info.OutputReservation.Status)
		require.NotContains(t, apiErr.Error(), "synthetic_only")
		require.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamRequestUnsent))
		require.False(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamRequestAttempted))
		require.Zero(t, mockTransport.calls.Load())
		require.Zero(t, hits.Load())
		require.True(t, types.IsSkipRetryError(apiErr))
		require.Equal(t, "stop", service.DecideRelayRetry(c, apiErr, 1).Action)
		require.Equal(t, heldSnapshot, exactSetupSnapshot(t, ctx, conn), "rejected payload must not enlarge the initial hold")

		// The eventual writer must use the original Key frozen in the receipt,
		// not a replacement from mutable request metadata.
		info.TokenId, info.TokenKey = exactSetupSecondKey, scopedWireOther
		firstErr := relay.RefundFailedRequestBilling(c, info, apiErr)
		secondErr := relay.RefundFailedRequestBilling(c, info, apiErr)
		// Do not query the shared pinned connection during an async refund.
		drainCtx, stop := context.WithTimeout(context.Background(), 8*time.Second)
		drainErr := drain.Drain(drainCtx)
		stop()
		exactSetupMust(t, "join immediate refund before reading PostgreSQL", drainErr)
		joined = true
		require.Same(t, apiErr, firstErr)
		require.Same(t, apiErr, secondErr)
		require.False(t, relay.RequestBillingDeliveryUnknown(c))

		final := readScopedWireOwner(t, ctx, db, requestID)
		require.Equal(t, model.BillingRefunded, final.State)
		require.Zero(t, final.ActualQuota)
		require.Zero(t, final.NextRetryAt)
		require.Empty(t, final.SettlementRecovery)
		require.Equal(t, held.UserID, final.UserID)
		require.Equal(t, held.Source, final.Source)
		require.Equal(t, held.TokenID, final.TokenID)
		require.Equal(t, held.TokenFingerprint, final.TokenFingerprint)
		require.Equal(t, held.SourceHeld, final.SourceHeld)
		require.Equal(t, held.TokenHeld, final.TokenHeld)
		require.Equal(t, held.PreConsumed, final.PreConsumed)
		require.Equal(t, held.Shares(), final.Shares())
		want := opening
		want.walletOperations, want.ledgerRows, want.ownerRows = 2, 2, 1
		require.Equal(t, want, exactSetupSnapshot(t, ctx, conn))
		checkScopedWireLedger(t, ctx, db, requestID, opening.paid, amount, true)

		replayOwner, err := model.RequestBillingRefund(ctx, held)
		exactSetupMust(t, "replay original refund admission", err)
		require.Equal(t, &final, replayOwner)
		applied, err := model.ApplyBillingRefund(ctx, requestID)
		exactSetupMust(t, "replay completed durable refund", err)
		require.False(t, applied, "the same request must not credit twice")
		require.Equal(t, final, readScopedWireOwner(t, ctx, db, requestID))
		require.Equal(t, want, exactSetupSnapshot(t, ctx, conn))
		checkScopedWireLedger(t, ctx, db, requestID, opening.paid, amount, true)
		require.Zero(t, mockTransport.calls.Load())
		require.Zero(t, hits.Load())
		c.Status(http.StatusNoContent)
	})
	router.ServeHTTP(recorder, in)
	require.Equal(t, http.StatusNoContent, recorder.Code, "fixture route did not finish its assertions")
}

func readScopedWireOwner(t *testing.T, ctx context.Context, db *gorm.DB, requestID string) model.BillingFinalization {
	t.Helper()
	var row model.BillingFinalization
	exactSetupMust(t, "read original scoped-wire receipt", db.WithContext(ctx).Where("request_id = ?", requestID).Take(&row).Error)
	require.Equal(t, requestID, row.RequestID)
	return row
}

func checkScopedWireLedger(t *testing.T, ctx context.Context, db *gorm.DB, requestID string, opening, amount int, refunded bool) {
	t.Helper()
	var rows []model.BalanceLedger
	exactSetupMust(t, "read original scoped-wire ledger entries",
		db.WithContext(ctx).Where("request_id = ?", requestID).Order("id").Find(&rows).Error)
	want := []struct {
		operation, reason, key string
		delta, before, after   int
	}{
		{"debit", model.LedgerReasonBillingPreConsume, "billing:preconsume:" + requestID, -amount, opening, opening - amount},
	}
	if refunded {
		want = append(want, struct {
			operation, reason, key string
			delta, before, after   int
		}{"credit", model.LedgerReasonBillingRefund, "billing:refund:" + requestID, amount, opening - amount, opening})
	}
	require.Len(t, rows, len(want))
	for i, wantRow := range want {
		row := rows[i]
		var op model.BalanceLedgerOperation
		exactSetupMust(t, "read scoped-wire ledger operation",
			db.WithContext(ctx).Where("id = ?", row.OperationId).Take(&op).Error)
		require.Equal(t, requestID, row.RequestId)
		require.Equal(t, "relay", row.ReferenceType)
		require.Equal(t, requestID, row.ReferenceId)
		require.Equal(t, exactSetupUser, row.UserId)
		require.Equal(t, string(model.AccountPaid), row.Account)
		require.Equal(t, wantRow.reason, row.Reason)
		require.EqualValues(t, wantRow.delta, row.Delta)
		require.EqualValues(t, wantRow.before, row.BalanceBefore)
		require.EqualValues(t, wantRow.after, row.BalanceAfter)
		require.Equal(t, wantRow.key, row.IdempotencyKey)
		require.Equal(t, row.OperationId, op.Id)
		require.Equal(t, exactSetupUser, op.UserId)
		require.Equal(t, wantRow.operation, op.Operation)
		require.Equal(t, wantRow.key, op.IdempotencyKey)
		require.EqualValues(t, wantRow.before, op.TotalBefore)
		require.EqualValues(t, wantRow.after, op.TotalAfter)
	}
}
