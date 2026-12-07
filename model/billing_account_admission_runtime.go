package model

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/netip"
	"net/url"
	"os"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Activation is a startup-only readback of an independently installed epoch.
// It creates no role/schema/policy and cannot retire an old process or login.
// The restricted login must be issued only after the old writers have drained.
type billingAdmissionRuntime struct {
	main      *gorm.DB
	pool      *sql.DB
	epoch     billingAdmissionWriterEpochExpectation
	origins   map[string]struct{}
	queryMode billingAdmissionQueryMode
}

var billingAdmissionRuntimeState atomic.Pointer[billingAdmissionRuntime]
var billingAdmissionRuntimeConfigure sync.Mutex

type billingAdmissionRuntimeConfig struct {
	Version                string   `json:"version"`
	SystemIdentifier       string   `json:"system_identifier"`
	DatabaseOID            int64    `json:"database_oid"`
	LoginOID               int64    `json:"login_oid"`
	OwnerOID               int64    `json:"owner_oid"`
	Generation             int64    `json:"generation"`
	CandidateSHA256        string   `json:"candidate_sha256"`
	RetiredLoginOIDs       []int64  `json:"retired_login_oids"`
	AllowedUpstreamOrigins []string `json:"allowed_upstream_origins"`
}

func parseBillingAdmissionRuntimeConfig(raw string) (billingAdmissionWriterEpochExpectation, map[string]struct{}, error) {
	var empty billingAdmissionWriterEpochExpectation
	if len(raw) == 0 || len(raw) > 8192 {
		return empty, nil, ErrBillingAccountAdmissionUnavailable
	}
	// Configuration is operator input. Still reject duplicate/case-folded keys:
	// an ambiguous reviewed manifest must not silently pick its last value.
	allowed := map[string]bool{"version": true, "system_identifier": true, "database_oid": true,
		"login_oid": true, "owner_oid": true, "generation": true, "candidate_sha256": true, "retired_login_oids": true,
		"allowed_upstream_origins": true}
	decoder := json.NewDecoder(strings.NewReader(raw))
	open, err := decoder.Token()
	if err != nil || open != json.Delim('{') {
		return empty, nil, ErrBillingAccountAdmissionUnavailable
	}
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		var value json.RawMessage
		if err != nil || !ok || !allowed[key] || decoder.Decode(&value) != nil {
			return empty, nil, ErrBillingAccountAdmissionUnavailable
		}
		delete(allowed, key)
	}
	close, err := decoder.Token()
	var extra any
	if err != nil || close != json.Delim('}') || len(allowed) != 0 || decoder.Decode(&extra) != io.EOF {
		return empty, nil, ErrBillingAccountAdmissionUnavailable
	}
	var cfg billingAdmissionRuntimeConfig
	if common.DecodeJsonStrict(bytes.NewBufferString(raw), &cfg) != nil || cfg.Version != "ordinary-wallet-v1" ||
		len(cfg.CandidateSHA256) != 2*sha256.Size || strings.ToLower(cfg.CandidateSHA256) != cfg.CandidateSHA256 {
		return empty, nil, ErrBillingAccountAdmissionUnavailable
	}
	digest, err := hex.DecodeString(cfg.CandidateSHA256)
	if err != nil {
		return empty, nil, ErrBillingAccountAdmissionUnavailable
	}
	epoch := billingAdmissionWriterEpochExpectation{systemID: cfg.SystemIdentifier, databaseOID: cfg.DatabaseOID,
		loginOID: cfg.LoginOID, ownerOID: cfg.OwnerOID, generation: cfg.Generation, retiredOID: append([]int64(nil), cfg.RetiredLoginOIDs...)}
	copy(epoch.candidate[:], digest)
	if _, valid := epoch.canonicalRoster(); !valid {
		return empty, nil, ErrBillingAccountAdmissionUnavailable
	}
	if len(cfg.AllowedUpstreamOrigins) == 0 || len(cfg.AllowedUpstreamOrigins) > 16 {
		return empty, nil, ErrBillingAccountAdmissionUnavailable
	}
	origins := make(map[string]struct{}, len(cfg.AllowedUpstreamOrigins))
	for _, origin := range cfg.AllowedUpstreamOrigins {
		if _, exists := origins[origin]; exists || !billingAdmissionCanonicalOrigin(origin) {
			return empty, nil, ErrBillingAccountAdmissionUnavailable
		}
		origins[origin] = struct{}{}
	}
	return epoch, origins, nil
}

func billingAdmissionCanonicalOrigin(raw string) bool {
	if len(raw) == 0 || len(raw) > 300 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || *u != (url.URL{Scheme: u.Scheme, Host: u.Host}) ||
		(u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || strings.ToLower(u.Host) != u.Host ||
		u.String() != raw || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		p, err := strconv.Atoi(port)
		if err != nil || p <= 0 || p > 65535 || strconv.Itoa(p) != port {
			return false
		}
	}
	host := u.Hostname()
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" || addr.Is4In6() || addr.String() != host {
			return false
		}
		if addr.Is4() && strings.ContainsAny(u.Host, "[]") {
			return false
		}
		return u.Scheme == "https" || addr.IsLoopback()
	}
	if u.Scheme != "https" || len(host) > 253 || strings.ContainsAny(host, "[]:%") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-') {
				return false
			}
		}
	}
	return true
}

// BillingAccountAdmissionUpstreamAllowed accepts only exact native Chat URLs
// under the immutable operator-supplied origin set. No request field can add an
// origin. HTTP is confined to explicitly configured literal loopback addresses.
func BillingAccountAdmissionUpstreamAllowed(raw string) bool {
	runtime := billingAdmissionRuntimeState.Load()
	u, err := url.Parse(raw)
	if runtime == nil || err != nil || *u != (url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/v1/chat/completions"}) {
		return false
	}
	_, allowed := runtime.origins[u.Scheme+"://"+u.Host]
	return allowed
}

// ConfigureBillingAccountAdmissionRuntime must run after the primary database
// is initialized and before ingress opens. Empty configuration preserves the
// ordinary path. An active epoch can never be disabled/replaced in-process.
func ConfigureBillingAccountAdmissionRuntime(raw string) error {
	billingAdmissionRuntimeConfigure.Lock()
	defer billingAdmissionRuntimeConfigure.Unlock()
	if billingAdmissionRuntimeState.Load() != nil {
		return ErrBillingAccountAdmissionUnavailable
	}
	queryMode, err := parseBillingAdmissionQueryMode(os.Getenv(billingAdmissionQueryModeEnvironment))
	if err != nil || (raw == "" && queryMode != billingAdmissionSimpleQueries) {
		return ErrBillingAccountAdmissionUnavailable
	}
	if raw == "" {
		return nil
	}
	epoch, origins, err := parseBillingAdmissionRuntimeConfig(raw)
	if err != nil {
		return err
	}
	actualCandidate, err := billingAdmissionRunningExecutableDigest()
	if err != nil || actualCandidate != epoch.candidate {
		return ErrBillingAccountAdmissionUnavailable
	}
	runtime := &billingAdmissionRuntime{main: DB, pool: ordinaryBillingAdmissionMainPool(DB), epoch: epoch, origins: origins, queryMode: queryMode}
	if runtime.pool == nil {
		return ErrBillingAccountAdmissionUnavailable
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := runtime.main.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := runtime.lock(tx); err != nil {
			return err
		}
		return checkBillingAccountAdmissionCatalogTx(tx)
	}); err != nil || ctx.Err() != nil {
		return ErrBillingAccountAdmissionUnavailable
	}
	if queryMode == billingAdmissionCachedQueries && probeBillingAdmissionPreparedPool(ctx, runtime.main, runtime.pool) != nil {
		return ErrBillingAccountAdmissionUnavailable
	}
	billingAdmissionRuntimeState.Store(runtime)
	if queryMode == billingAdmissionCachedQueries {
		common.SysLog("billing_account_admission_query_mode=" + billingAdmissionCachedQueryModeName)
	}
	return nil
}

// Bind the manifest to the running artifact, not just another database value.
// Linux's proc handle remains bound to this process's executable inode even if
// an operator replaces the on-disk pathname during an upgrade.
func billingAdmissionRunningExecutableDigest() ([sha256.Size]byte, error) {
	var digest [sha256.Size]byte
	path := "/proc/self/exe"
	if goruntime.GOOS != "linux" {
		var err error
		path, err = os.Executable()
		if err != nil {
			return digest, ErrBillingAccountAdmissionUnavailable
		}
	}
	executable, err := os.Open(path)
	if err != nil {
		return digest, ErrBillingAccountAdmissionUnavailable
	}
	defer executable.Close()
	info, err := executable.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return digest, ErrBillingAccountAdmissionUnavailable
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, executable); err != nil {
		return digest, ErrBillingAccountAdmissionUnavailable
	}
	copy(digest[:], hash.Sum(nil))
	return digest, nil
}

func BillingAccountAdmissionRuntimeEnabled() bool { return billingAdmissionRuntimeState.Load() != nil }

func (runtime *billingAdmissionRuntime) lock(tx *gorm.DB) error {
	if runtime == nil || DB != runtime.main || ordinaryBillingAdmissionMainPool(DB) != runtime.pool {
		return ErrBillingAccountAdmissionUnavailable
	}
	return lockBillingAdmissionWriterEpochTx(tx, runtime.main, runtime.pool, runtime.epoch)
}

func readBillingAdmissionRuntimePolicy(tx *gorm.DB, userID int) (BillingAccountAdmissionPolicy, error) {
	row, err := readBillingAccountAdmissionQualifiedPolicyTx(tx, userID)
	if err != nil {
		return BillingAccountAdmissionPolicy{}, err
	}
	if row.state == billingAdmissionPolicyAbsent {
		return BillingAccountAdmissionPolicy{UserID: userID}, nil
	}
	policy, valid := row.validatedPolicy()
	if !valid {
		return BillingAccountAdmissionPolicy{}, ErrBillingAccountAdmissionUnavailable
	}
	return policy, nil
}

// BillingAccountAdmissionIngressPolicy is an authenticated ingress read, never
// dispatch authority. Even an absent policy is re-read by the reservation TX so
// an enrollment after this snapshot cannot take an unguarded funding path.
func BillingAccountAdmissionIngressPolicy(ctx context.Context, userID int) (BillingAccountAdmissionPolicy, error) {
	runtime := billingAdmissionRuntimeState.Load()
	if runtime == nil || ctx == nil || ctx.Err() != nil || userID <= 0 {
		return BillingAccountAdmissionPolicy{}, ErrBillingAccountAdmissionUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var policy BillingAccountAdmissionPolicy
	err := runtime.main.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := runtime.lock(tx); err != nil {
			return err
		}
		var err error
		policy, err = readBillingAdmissionRuntimePolicy(tx, userID)
		return err
	})
	if err != nil || ctx.Err() != nil || billingAdmissionRuntimeState.Load() != runtime {
		return BillingAccountAdmissionPolicy{}, ErrBillingAccountAdmissionUnavailable
	}
	return policy, nil
}

// BeginBillingAccountAdmissionDispatch keeps the immutable epoch's FOR SHARE
// lock until the actual native HTTP attempt has returned headers or failed.
// Rotation's FOR UPDATE cannot overtake a paused old sender. Only this request's
// held receipt is locked across network I/O; the hot financial-user row is not.
// The release rolls back a read-only-in-effect transaction and performs no
// settlement/refund. The caller must consume its fresh local session once.
// The returned generation is diagnostic evidence from this exact checked epoch,
// not authority to begin another attempt.
func BeginBillingAccountAdmissionDispatch(ctx context.Context, expected BillingFinalization, policy BillingAccountAdmissionPolicy) (func(), int64, error) {
	runtime := billingAdmissionRuntimeState.Load()
	if runtime == nil || ctx == nil || ctx.Err() != nil || !policy.validForUser(expected.UserID) ||
		expected.Source != "wallet" || expected.State != BillingHeld || expected.validate() != nil {
		return nil, 0, ErrBillingAccountAdmissionUnavailable
	}
	// Client cancellation stops HTTP, but must not release the epoch ahead of
	// that transport returning. The native sender owns release on every path.
	dispatchCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	preflightTimeout := time.AfterFunc(5*time.Second, cancel)
	defer preflightTimeout.Stop()
	tx := runtime.main.WithContext(dispatchCtx).Begin(&sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if tx.Error != nil {
		cancel()
		return nil, 0, ErrBillingAccountAdmissionUnavailable
	}
	var once sync.Once
	release := func() { once.Do(func() { _ = tx.Rollback().Error; cancel() }) }
	fail := func() (func(), int64, error) { release(); return nil, 0, ErrBillingAccountAdmissionUnavailable }
	if err := tx.Exec(`SELECT pg_catalog.set_config('idle_in_transaction_session_timeout','0',true),
 pg_catalog.set_config('transaction_timeout','0',true), pg_catalog.set_config('lock_timeout','3s',true),
 pg_catalog.set_config('statement_timeout','5s',true)`).Error; err != nil {
		return fail()
	}
	if runtime.lock(tx) != nil {
		return fail()
	}
	var held BillingFinalization
	if err := tx.Table(ordinaryBillingAdmissionOwnerTable).Clauses(clause.Locking{Strength: "SHARE"}).
		Where("request_id = ?", expected.RequestID).First(&held).Error; err != nil ||
		held.State != BillingHeld || !sameBillingIdentity(held, expected) {
		return fail()
	}
	// The final reservation already checked total exposure under the financial
	// user lock, even for a zero increase. Dispatch cannot increase that hold.
	// Recheck the immutable policy and held identity without keeping the hot
	// user's financial row locked while the network is waiting for headers.
	currentPolicy, err := readBillingAdmissionRuntimePolicy(tx, held.UserID)
	if err != nil || currentPolicy != policy {
		return fail()
	}
	if ctx.Err() != nil || dispatchCtx.Err() != nil || !preflightTimeout.Stop() || billingAdmissionRuntimeState.Load() != runtime {
		return fail()
	}
	return release, runtime.epoch.generation, nil
}
