package model

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const laneSSEChildEnvironment = "TEST_LANE_SSE_FIXTURE_CHILD"

type laneSSEChildInput struct {
	Binding     billingLaneV1Binding
	RequestID   string
	QuoteDigest [sha256.Size]byte
	Reserved    int
	Endpoint    string
	RotationID  string
}

type laneSSEChildReceipt struct {
	PID                   int    `json:"pid"`
	Backend               int    `json:"backend"`
	RequestID             string `json:"request_id"`
	State                 string `json:"state"`
	Actual                int    `json:"actual"`
	Replayed              bool   `json:"replayed"`
	RotationID            string `json:"rotation_id,omitempty"`
	NextEpoch             int64  `json:"next_epoch,omitempty"`
	InitialLeaseExpiresAt int64  `json:"initial_lease_expires_at,omitempty"`
}

// A dedicated TestMain branch reopens only this already-created fixture. It
// performs no migrations, DDL, production discovery or automatic refund. The
// observing process is killed only after the parent independently reads the
// durable original evidence; replacement processes have no transport attempt.
func runLaneSSEFixtureChild() int {
	mode := os.Getenv(laneSSEChildEnvironment)
	if mode != "observe-and-wait" && mode != "settle-original" && mode != "begin-rotation-and-wait" && mode != "resume-rotation" || os.Getenv(laneOuterCommitOptIn) != "isolated-real-commit" {
		return 41
	}
	cfg, err := pgx.ParseConfig(os.Getenv("TEST_MODEL_POSTGRES_DSN"))
	if err != nil || !net.ParseIP(cfg.Host).IsLoopback() || !strings.HasPrefix(cfg.Database, "newapi_lane_fixture_") ||
		!strings.HasPrefix(cfg.User, "newapi_lane_fixture_") || cfg.TLSConfig != nil || len(cfg.Fallbacks) != 0 {
		return 42
	}
	inputReader := bufio.NewReaderSize(os.Stdin, 16<<10)
	line, err := inputReader.ReadSlice('\n')
	var input laneSSEChildInput
	if err != nil || len(line) > 16<<10 || common.Unmarshal(line, &input) != nil || !input.Binding.valid() {
		return 43
	}
	b := input.Binding
	ref := PaidLaneV1OwnerRef{RequestID: input.RequestID, LaneID: b.LaneID, Epoch: b.Epoch, Generation: b.Generation,
		UserID: b.UserID, TokenID: b.TokenID, TokenFingerprint: b.TokenFingerprint, TokenRevision: b.TokenRevision,
		UserAuthVersion: b.UserAuthVersion, UserRevision: b.UserRevision, QuoteDigest: input.QuoteDigest, Reserved: input.Reserved}
	if !ref.valid() {
		return 43
	}
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	cfg.ConnectTimeout = 3 * time.Second
	cfg.RuntimeParams = map[string]string{"application_name": "lane_sse_fixture_child", "search_path": "public", "statement_timeout": "5000", "lock_timeout": "1000", "lane_v1.fixture_mode": "isolated"}
	pool := stdlib.OpenDB(*cfg)
	defer pool.Close()
	pool.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pool.Conn(ctx)
	if err != nil {
		return 44
	}
	defer conn.Close()
	var allowed bool
	var backend int
	err = conn.QueryRowContext(ctx, `SELECT pg_backend_pid(),current_database()=$1 AND current_user=$2 AND session_user=$2
	 AND pg_get_userbyid(d.datdba)=current_user AND NOT pg_is_in_recovery()
	 AND NOT (r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
	 AND NOT EXISTS(SELECT 1 FROM pg_auth_members WHERE member=r.oid)
	 AND current_setting('server_version_num') IN ('180006','180007')
	 AND current_setting('fsync')='on' AND current_setting('synchronous_commit')='on' AND current_setting('full_page_writes')='on'
	 AND to_regclass('public.billing_lane_grants_v1') IS NOT NULL
	 FROM pg_database d JOIN pg_roles r ON r.rolname=current_user WHERE d.datname=current_database()`, cfg.Database, cfg.User).Scan(&backend, &allowed)
	if err != nil || !allowed || backend <= 0 {
		return 45
	}
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conn, PreferSimpleProtocol: true}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return 46
	}
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	common.RedisEnabled = false
	common.BatchUpdateEnabled = false
	initCol()
	store := &PaidLaneV1Store{db: db, cap: billingLaneV1LabCapability{isolatedFixture: true}}
	var receipt PaidLaneV1Receipt
	output := laneSSEChildReceipt{PID: os.Getpid(), Backend: backend, RequestID: ref.RequestID}
	if mode == "begin-rotation-and-wait" || mode == "resume-rotation" {
		plan := laneRotationPlan(ref)
		if input.Endpoint != "" || input.RotationID != plan.RotationID {
			return 47
		}
		if _, err := store.Lookup(ctx, ref); err != nil {
			return 48
		}
		output.RotationID = plan.RotationID
		if mode == "begin-rotation-and-wait" {
			fresh, beginErr := store.beginRotation(ctx, plan)
			if beginErr != nil {
				return 49
			}
			output.State, output.Replayed = "lane_rotation_stopped", !fresh
		} else {
			rotated, rotationErr := store.resumeRotation(ctx, plan.RotationID)
			if rotationErr != nil || !rotated.Committed || rotated.RotationID != plan.RotationID || !rotated.Next.binding().same(plan.nextBinding()) {
				return 50
			}
			output.State, output.Replayed = "lane_rotation_funded", rotated.Replayed
			output.NextEpoch, output.InitialLeaseExpiresAt = rotated.Next.Epoch, rotated.InitialLeaseExpiresAt
		}
	} else if mode == "observe-and-wait" {
		if input.RotationID != "" {
			return 47
		}
		transport, transportErr := newPaidLaneV1LoopbackSSETransport(store.cap, input.Endpoint, 1)
		if transportErr != nil {
			return 47
		}
		_, attempt, dispatchErr := store.PrepareFencedDispatch(ctx, ref, sha256.Sum256([]byte(laneSSERequest)), "127.0.0.1")
		if dispatchErr != nil {
			return 48
		}
		custody, startErr := attempt.startNativeSSE(ctx, []byte(laneSSERequest), transport)
		if startErr != nil {
			return 49
		}
		receipt, err = custody.Observe(ctx)
	} else {
		if input.Endpoint != "" || input.RotationID != "" {
			return 47 // a replacement never even accepts an upstream target
		}
		receipt, err = store.Settle(ctx, ref)
	}
	if mode == "observe-and-wait" || mode == "settle-original" {
		if err != nil || !receipt.Committed || receipt.Owner != ref || receipt.Actual != 5 {
			return 50
		}
		output.State, output.Actual, output.Replayed = receipt.State, receipt.Actual, receipt.Replayed
	}
	out, err := common.Marshal(output)
	if err != nil {
		return 51
	}
	if _, err = fmt.Fprintln(os.Stdout, "LANE_SSE_CHILD "+string(out)); err != nil {
		return 52
	}
	if mode == "observe-and-wait" || mode == "begin-rotation-and-wait" {
		// Parent must witness actual SIGKILL + Wait after reading the committed
		// owner. EOF is not counted as a simulated crash or automatic settlement.
		_, _ = io.Copy(io.Discard, inputReader)
		return 53
	}
	return 0
}

type laneSSEChild struct {
	command *exec.Cmd
	stdin   io.WriteCloser
	waited  bool
	output  bytes.Buffer
}

func startLaneSSEChild(t *testing.T, mode string, input laneSSEChildInput) (*laneSSEChild, laneSSEChildReceipt) {
	t.Helper()
	child := &laneSSEChild{command: exec.CommandContext(t.Context(), os.Args[0])}
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, laneSSEChildEnvironment+"=") {
			child.command.Env = append(child.command.Env, value)
		}
	}
	child.command.Env = append(child.command.Env, laneSSEChildEnvironment+"="+mode)
	child.command.Stderr = &child.output
	var err error
	child.stdin, err = child.command.StdinPipe()
	require.NoError(t, err)
	stdout, err := child.command.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, child.command.Start())
	t.Cleanup(func() {
		_ = child.stdin.Close()
		if !child.waited {
			_ = child.command.Process.Kill()
			_ = child.command.Wait()
		}
	})
	raw, err := common.Marshal(input)
	require.NoError(t, err)
	_, err = child.stdin.Write(append(raw, '\n'))
	require.NoError(t, err)
	result := make(chan laneSSEChildReceipt, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			if value, ok := strings.CutPrefix(scanner.Text(), "LANE_SSE_CHILD "); ok {
				var receipt laneSSEChildReceipt
				if common.Unmarshal([]byte(value), &receipt) == nil {
					result <- receipt
					return
				}
			}
		}
		result <- laneSSEChildReceipt{}
	}()
	var receipt laneSSEChildReceipt
	select {
	case receipt = <-result:
	case <-time.After(10 * time.Second):
		t.Fatal("isolated SSE child did not acknowledge its durable original owner")
	}
	if receipt.PID <= 0 {
		err := child.command.Wait()
		child.waited = true
		t.Fatalf("isolated SSE child exited without a receipt: %v; stderr=%s", err, child.output.String())
	}
	require.Positive(t, receipt.PID)
	require.Positive(t, receipt.Backend)
	require.Equal(t, child.command.Process.Pid, receipt.PID)
	require.Equal(t, input.RequestID, receipt.RequestID)
	return child, receipt
}

func assertLaneSSEProcessRecovery(t *testing.T, f laneCommittedPGFixture) {
	t.Helper()
	probe := newLaneSSEProbe(t, f.store.cap, false, false, 0, laneSSEFinish+laneSSEUsage+laneSSEDone)
	ref, _ := laneSSEAdmit(t, f, probe, "sse-process-recovery", 3600)
	input := laneSSEChildInput{Binding: ref.binding(), RequestID: ref.RequestID, QuoteDigest: ref.QuoteDigest, Reserved: ref.Reserved, Endpoint: probe.transport.endpoint}
	old, observed := startLaneSSEChild(t, "observe-and-wait", input)
	require.Equal(t, "lane_observed_v1", observed.State)
	f.assertState(t, ref, "lane_observed_v1", 70, 30, 0, 1, 0, 0)
	require.NoError(t, old.command.Process.Signal(syscall.SIGKILL))
	err := old.command.Wait()
	old.waited = true
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit)
	status, ok := exit.Sys().(syscall.WaitStatus)
	require.True(t, ok)
	require.True(t, status.Signaled())
	require.Equal(t, syscall.SIGKILL, status.Signal())
	f.assertState(t, ref, "lane_observed_v1", 70, 30, 0, 1, 0, 0)
	input.Endpoint = ""
	var replacementPID int
	for i := range 2 {
		next, settled := startLaneSSEChild(t, "settle-original", input)
		require.NotEqual(t, old.command.Process.Pid, settled.PID)
		require.NotEqual(t, observed.Backend, settled.Backend)
		require.Equal(t, "lane_settled_v1", settled.State)
		require.Equal(t, i != 0, settled.Replayed)
		err := next.command.Wait()
		next.waited = true
		require.NoError(t, err, next.output.String())
		if i == 0 {
			replacementPID = settled.PID
		}
	}
	f.assertState(t, ref, "lane_settled_v1", 95, 0, 5, 0, 1, 0)
	require.EqualValues(t, 1, probe.requests.Load())
	require.EqualValues(t, 1, probe.complete.Load())
	t.Logf("sse_process_recovery old_pid=%d old_backend=%d death=SIGKILL replacement_pid=%d upstream=1 original_request=%s settled_events=1", observed.PID, observed.Backend, replacementPID, ref.RequestID)
}
