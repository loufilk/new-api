//go:build scoped_chat_original_pg_qa

package model

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/internal/scopedchatmockqa"
	"github.com/QuantumNous/new-api/internal/scopedoriginalpgqa"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var scopedExternalQAOpen atomic.Bool

type scopedExternalQAContextKey struct{}

// ScopedChatExternalQA is an opaque, single-case QA adapter, not a production
// authentication proof. Only an external test that actually installs TokenAuth,
// RequestId, and ModelRequestRateLimit proves those middleware were executed.
// The bridge additionally binds the fixture's own random bearer, request nonce,
// exact wire and DB identities. No caller supplies a wallet, usage, price, URL,
// credentials, receiver, terminal or an accounting callback.
type ScopedChatExternalQA struct{ state *scopedChatExternalQAState }

type scopedChatExternalQAState struct {
	mu                                    sync.Mutex
	self                                  *ScopedChatExternalQA
	lifetime                              context.Context
	stop                                  context.CancelFunc
	pool                                  *sql.DB
	store                                 *ScopedChatClaimStore
	user                                  User
	key                                   Token
	prepared, requested, observed, closed atomic.Bool
	plan                                  *scopedchatmockqa.Plan
	requestID                             string
	seeded                                bool
	requestCleanup                        func()
}

func (ScopedChatExternalQA) String() string   { return "[isolated scoped Chat QA]" }
func (ScopedChatExternalQA) GoString() string { return "[isolated scoped Chat QA]" }
func (ScopedChatExternalQA) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[isolated scoped Chat QA]")
}

// OpenScopedOriginalPGExternalQA applies the original exact selector and
// independent cluster/role/generation guard before exposing anything. It uses
// the same dedicated database and schema as the model fixture, never a temp
// schema or caller database. The test must execute alone with no prior DB init.
// This function does not migrate, install roles, seed data, serve or send.
func OpenScopedOriginalPGExternalQA(ctx context.Context) (*ScopedChatExternalQA, error) {
	if ctx == nil || ctx.Err() != nil || !flag.Parsed() || DB != nil || LOG_DB != nil {
		return nil, errScopedOriginalPGFixture
	}
	explicit := false
	flag.Visit(func(f *flag.Flag) { explicit = explicit || f.Name == "test.count" })
	if !scopedoriginalpgqa.ExactSelectors(func(name string) (string, bool) {
		f := flag.Lookup(name)
		if f == nil {
			return "", false
		}
		return f.Value.String(), true
	}, explicit) {
		return nil, errScopedOriginalPGFixture
	}
	cfg, expected, err := scopedOriginalPGConfig()
	if err != nil || !scopedExternalQAOpen.CompareAndSwap(false, true) {
		return nil, errScopedOriginalPGFixture
	}
	lifetime, stop := context.WithTimeout(ctx, 40*time.Second)
	pool := stdlib.OpenDB(*cfg)
	fail := func() (*ScopedChatExternalQA, error) {
		stop()
		_ = pool.Close()
		return nil, errScopedOriginalPGFixture
	}
	pool.SetMaxOpenConns(2)
	pool.SetMaxIdleConns(1)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Discard})
	if err != nil {
		return fail()
	}
	if err = db.WithContext(lifetime).Transaction(func(tx *gorm.DB) error {
		if err := scopedOriginalPGPreflight(tx, cfg, lifetime, expected); err != nil {
			return err
		}
		return scopedExternalQAPreflight(tx)
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted}); err != nil {
		return fail()
	}
	store, err := newScopedChatClaimStoreForIsolatedWriter(lifetime, db, expected)
	if err != nil {
		return fail()
	}
	DB, LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	common.RedisEnabled, common.BatchUpdateEnabled = false, false
	initCol()
	q := &ScopedChatExternalQA{state: &scopedChatExternalQAState{lifetime: lifetime, stop: stop, pool: pool, store: &store}}
	q.state.self = q
	return q, nil
}

func (q *ScopedChatExternalQA) live() bool {
	return q != nil && q.state != nil && q.state.self == q && q.state.store != nil && q.state.pool != nil && q.state.lifetime != nil && q.state.lifetime.Err() == nil && !q.state.closed.Load() && DB == q.state.store.db && LOG_DB == q.state.store.db
}

func (q *ScopedChatExternalQA) Close() {
	if q != nil && q.state != nil && q.state.self == q && q.state.closed.CompareAndSwap(false, true) {
		if q.state.stop != nil {
			q.state.stop()
		}
		q.state.mu.Lock()
		defer q.state.mu.Unlock()
		if q.state.requestCleanup != nil {
			q.state.requestCleanup()
		}
		if q.state.plan != nil {
			q.state.plan.Close()
		}
		if q.state.pool != nil {
			_ = q.state.pool.Close()
		}
	}
}

// Prepare seeds only this one paid-wallet/finite-Key/single-channel fixture in
// the already verified empty disposable DB. The secret stays inside this handle
// and the synthetic request; String/Format never return it.
func (q *ScopedChatExternalQA) Prepare() error {
	if q == nil || q.state == nil {
		return errScopedOriginalPGFixture
	}
	q.state.mu.Lock()
	defer q.state.mu.Unlock()
	if !q.live() || !q.state.prepared.CompareAndSwap(false, true) {
		return errScopedOriginalPGFixture
	}
	q.state.user = User{Username: "synthetic-scoped-external", AffCode: "scoped-external", Status: common.UserStatusEnabled, Role: common.RoleCommonUser,
		Group: scopedchatmockqa.Group, Quota: 1000, QuotaPaid: 1000, CacheRevision: 1, AuthVersion: 1}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return errScopedOriginalPGFixture
	}
	ip := "127.0.0.1"
	q.state.key = Token{Name: "synthetic-scoped-external-key", Key: hex.EncodeToString(raw[:]), Status: common.TokenStatusEnabled, RemainQuota: 1000,
		ExpiredTime: -1, CacheRevision: 1, Group: scopedchatmockqa.Group, AllowIps: &ip}
	err := q.state.store.db.WithContext(q.state.lifetime).Transaction(func(tx *gorm.DB) error {
		if err := q.state.store.checkTx(tx); err != nil {
			return err
		}
		if err := scopedExternalQAPreflight(tx); err != nil {
			return err
		}
		if err := tx.Create(&q.state.user).Error; err != nil {
			return err
		}
		q.state.key.UserId = q.state.user.Id
		if err := tx.Create(&q.state.key).Error; err != nil {
			return err
		}
		if err := tx.Create(&Channel{Id: scopedchatmockqa.Channel, Name: "synthetic-scoped-no-credential", Key: ""}).Error; err != nil {
			return err
		}
		return tx.Create(&[]Option{
			{Key: groupConfigVersionOptionKey, Value: strconv.Itoa(scopedchatmockqa.PolicyVersion)},
			{Key: "GroupRatio", Value: `{"default":1,"newapi-loopback-isolated":1}`},
		}).Error
	})
	if err != nil {
		return errScopedOriginalPGFixture
	}
	q.state.seeded = true
	return nil
}

// Request creates the one exact synthetic request for the real middleware.
// RequestId may derive its context; the unexported nonce survives derivation.
// Tests may clone this request for rejected-auth cases but cannot nominate a
// different body, identity or destination as successful scoped traffic.
func (q *ScopedChatExternalQA) Request(ctx context.Context) (*http.Request, error) {
	if q == nil || q.state == nil {
		return nil, errScopedOriginalPGFixture
	}
	q.state.mu.Lock()
	defer q.state.mu.Unlock()
	if !q.live() || !q.state.seeded || q.state.user.Id <= 0 || q.state.key.Id <= 0 || ctx == nil || ctx.Err() != nil || !q.state.requested.CompareAndSwap(false, true) {
		return nil, errScopedOriginalPGFixture
	}
	deadline, bounded := q.state.lifetime.Deadline()
	if !bounded {
		return nil, errScopedOriginalPGFixture
	}
	requestCtx, cancel := context.WithDeadline(ctx, deadline)
	stopOwner := context.AfterFunc(q.state.lifetime, cancel)
	q.state.requestCleanup = func() { stopOwner(); cancel() }
	r, err := http.NewRequestWithContext(context.WithValue(requestCtx, scopedExternalQAContextKey{}, q), http.MethodPost, "http://127.0.0.1/v1/chat/completions", bytes.NewBufferString(scopedchatmockqa.Wire))
	if err != nil {
		q.state.requestCleanup()
		return nil, errScopedOriginalPGFixture
	}
	r.RemoteAddr = "127.0.0.1:40000"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer sk-"+q.state.key.Key)
	return r, nil
}

// FixtureIDs returns only synthetic DB IDs for independent readback.
func (q *ScopedChatExternalQA) FixtureIDs() (int, int) {
	if q == nil || q.state == nil {
		return 0, 0
	}
	q.state.mu.Lock()
	defer q.state.mu.Unlock()
	return q.state.user.Id, q.state.key.Id
}
func (q *ScopedChatExternalQA) RequestID() string {
	if q == nil || q.state == nil {
		return ""
	}
	q.state.mu.Lock()
	defer q.state.mu.Unlock()
	return q.state.requestID
}
func (q *ScopedChatExternalQA) MockRequests() int {
	if q == nil || q.state == nil {
		return 0
	}
	q.state.mu.Lock()
	defer q.state.mu.Unlock()
	if q.state.plan == nil {
		return 0
	}
	return q.state.plan.RequestCount()
}

// Observe is a QA handler seam, not a replacement for TokenAuth/Distribute.
// The external test must run genuine middleware before it. It independently
// matches the fixture-only bearer and immutable wire, then drives original
// reserve -> durable Claim -> owned one-send transport -> original observation.
// It deliberately stops at pending settlement so the test can invoke the actual
// service funding factory and RecoverBillingSettlements, not copied callbacks.
func (q *ScopedChatExternalQA) Observe(c *gin.Context) error {
	if q == nil || q.state == nil {
		return errScopedOriginalPGFixture
	}
	q.state.mu.Lock()
	defer q.state.mu.Unlock()
	if !q.live() || c == nil || c.IsAborted() || c.Request == nil || !q.state.requested.Load() {
		return errScopedOriginalPGFixture
	}
	r := c.Request
	ctx := r.Context()
	if ctx.Err() != nil || ctx.Value(scopedExternalQAContextKey{}) != q || r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || r.URL.RawQuery != "" || c.ClientIP() != "127.0.0.1" ||
		len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer sk-"+q.state.key.Key)) != 1 ||
		c.GetInt("id") != q.state.user.Id || c.GetInt("token_id") != q.state.key.Id || c.GetBool("token_unlimited_quota") || c.GetString("token_key") != q.state.key.Key ||
		c.GetInt64(GroupConfigVersionContextKey) != scopedchatmockqa.PolicyVersion || common.GetContextKeyString(c, constant.ContextKeyUsingGroup) != scopedchatmockqa.Group || r.Body == nil {
		return errScopedOriginalPGFixture
	}
	id := c.GetString(common.RequestIdKey)
	if id == "" || len(id) > 64 || ctx.Value(common.RequestIdKey) != id {
		return errScopedOriginalPGFixture
	}
	wire, err := io.ReadAll(io.LimitReader(r.Body, int64(len(scopedchatmockqa.Wire)+1)))
	if err != nil || !bytes.Equal(wire, []byte(scopedchatmockqa.Wire)) {
		return errScopedOriginalPGFixture
	}
	r.Body = io.NopCloser(bytes.NewReader(wire))
	if !q.state.observed.CompareAndSwap(false, true) {
		return ErrScopedChatClaimConflict
	}
	q.state.requestID = id
	const reserved = 100
	auth := BillingFinalization{RequestID: id, Source: "wallet", UserID: q.state.user.Id, TokenID: q.state.key.Id, TokenFingerprint: BillingTokenFingerprint(q.state.key.Key)}
	planned := auth
	planned.State = BillingHeld
	planned.SourceHeld = reserved
	planned.TokenHeld = reserved
	planned.PreConsumed = reserved
	planned.Paid = reserved
	digest, err := scopedChatOwnerDigest(planned)
	if err != nil {
		return errScopedOriginalPGFixture
	}
	decoded, err := hex.DecodeString(digest)
	if err != nil || len(decoded) != sha256.Size {
		return errScopedOriginalPGFixture
	}
	plan, err := scopedchatmockqa.Pin(ctx, id, [sha256.Size]byte(decoded))
	if err != nil {
		return errScopedOriginalPGFixture
	}
	q.state.plan = plan
	quote, target, err := plan.Bind(reserved, id, [sha256.Size]byte(decoded), wire)
	if err != nil {
		return errScopedOriginalPGFixture
	}
	in := ScopedChatClaimInput{Owner: auth, ClientIP: "127.0.0.1", Quote: quote, TargetDigest: target, TokenRevision: q.state.key.CacheRevision, UserRevision: q.state.user.CacheRevision, UserAuthVersion: q.state.user.AuthVersion,
		Recovery: BillingSettlementRecovery{Version: 1, AccountOrder: []string{"paid"}, ChannelID: scopedchatmockqa.Channel}}
	binding, err := scopedChatBinding(in)
	if err != nil {
		return errScopedOriginalPGFixture
	}
	receiver := &scopedChatReservationReceiver{invocation: newScopedChatInvocation(ctx), store: q.state.store, authorization: auth, target: reserved, binding: binding,
		requireAccountAdmission: os.Getenv(billingAccountAdmissionQAEnv) == billingAccountAdmissionQAValue}
	held, attempt, err := reserveBillingFinalization(ctx, auth, nil, reserved, func(tx *gorm.DB, receipt *BillingFinalization) error {
		debit, err := DebitQuotaTx(tx, LedgerEntry{UserId: receipt.UserID, Delta: reserved, Reason: LedgerReasonBillingPreConsume, ReferenceType: "relay", ReferenceId: id, RequestId: id, IdempotencyKey: "billing:preconsume:" + id}, AccountPaid)
		if err != nil || debit == nil || debit.Replayed || debit.OperationID <= 0 {
			return errScopedOriginalPGFixture
		}
		shares, err := WalletRequestReceiptTx(tx, receipt.UserID, id)
		if err != nil || len(shares) != 1 || shares[0] != (LedgerShare{Account: AccountPaid, Amount: reserved}) {
			return errScopedOriginalPGFixture
		}
		if err = ReserveBillingTokenTx(tx, receipt, reserved, false); err != nil {
			return err
		}
		receipt.SourceHeld, receipt.TokenHeld, receipt.Paid = reserved, reserved, reserved
		return nil
	}, receiver)
	if err != nil {
		return scopedExternalQAError(err)
	} // including unknown COMMIT: never dispatch/refund/retry
	in.Owner, in.ReservationAttempt = held, attempt
	claim, err := q.state.store.Claim(ctx, in)
	if err != nil {
		return scopedExternalQAError(err)
	}
	response, err := plan.SendOwned(ctx, claim)
	if err != nil {
		return scopedExternalQAError(err)
	} // retain unknown
	terminal := scopedOriginalQAOwnedTerminal(ctx, plan, claim, response)
	if terminal == nil {
		return ErrScopedChatClaimConflict
	}
	observed, err := q.state.store.observeOwnedTerminal(ctx, claim, terminal)
	if err != nil {
		return scopedExternalQAError(err)
	}
	if observed.ReviewRequired || observed.Replayed {
		return ErrScopedChatClaimConflict
	}
	return nil
}

func scopedExternalQAError(err error) error {
	if errors.Is(err, ErrScopedChatClaimCommitUnknown) {
		return ErrScopedChatClaimCommitUnknown
	}
	if errors.Is(err, ErrScopedChatClaimConflict) {
		return ErrScopedChatClaimConflict
	}
	if errors.Is(err, ErrBillingAccountAdmissionLimit) {
		return ErrBillingAccountAdmissionLimit
	}
	return errScopedOriginalPGFixture
}

// External middleware adds this one read-only configuration table. It remains
// a separate guard: the original model-only fixture keeps its exact schema and
// behavior. Only the independent installer may create it; runtime never does.
func scopedExternalQAPreflight(tx *gorm.DB) error {
	if tx == nil {
		return errScopedOriginalPGFixture
	}
	var safe bool
	err := tx.Raw(`SELECT count(*)=1 AND bool_and(c.relkind='r' AND c.relpersistence='p'
 AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity AND NOT pg_catalog.row_security_active(c.oid)
 AND c.relowner<>r.oid AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE i.inhparent=c.oid OR i.inhrelid=c.oid)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_trigger t WHERE t.tgrelid=c.oid)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_rewrite w WHERE w.ev_class=c.oid)
 AND pg_catalog.has_table_privilege(current_user, c.oid, 'SELECT')
 AND NOT pg_catalog.has_table_privilege(current_user, c.oid, 'INSERT,UPDATE,DELETE,TRUNCATE,TRIGGER,REFERENCES,MAINTAIN')
 AND NOT pg_catalog.has_any_column_privilege(current_user, c.oid, 'INSERT,UPDATE,REFERENCES')
 AND (SELECT count(*)=6 AND bool_and(a.attnotnull AND a.attgenerated='' AND a.attidentity='' AND
   CASE a.attname WHEN 'user_id' THEN pg_catalog.format_type(a.atttypid,a.atttypmod)='bigint'
   WHEN 'enabled' THEN pg_catalog.format_type(a.atttypid,a.atttypmod)='boolean'
   WHEN 'reply' THEN pg_catalog.format_type(a.atttypid,a.atttypmod)='text'
   WHEN 'revision' THEN pg_catalog.format_type(a.atttypid,a.atttypmod)='bigint'
   WHEN 'updated_at' THEN pg_catalog.format_type(a.atttypid,a.atttypmod)='bigint'
   WHEN 'updated_by' THEN pg_catalog.format_type(a.atttypid,a.atttypmod)='bigint' ELSE false END)
   FROM pg_catalog.pg_attribute a WHERE a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped))
 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 JOIN pg_catalog.pg_roles r ON r.rolname=session_user
 WHERE n.nspname='public' AND c.relname='user_call_interceptions'`).Row().Scan(&safe)
	if err != nil || !safe {
		return errScopedOriginalPGFixture
	}
	err = tx.Raw(`SELECT NOT EXISTS (SELECT 1 FROM public.user_call_interceptions)
 AND NOT EXISTS (SELECT 1 FROM public.options)`).Row().Scan(&safe)
	if err != nil || !safe {
		return errScopedOriginalPGFixture
	}
	return nil
}
