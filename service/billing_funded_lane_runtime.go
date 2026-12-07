package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/lifecycle"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// A provider qualification is supplied by the operator for a particular
// deployment/account/credential and billing-policy revision. MaxBilledInput is
// a qualified provider ceiling, including implicit framing/context, never a
// tokenizer estimate. The profile covers only native plain text with the
// requested output cap covering ALL billed output and no extra fee classes.
// There is deliberately no default provider qualification.
type FundedLaneProviderQualification struct {
	ID                   string `json:"id"`
	EvidenceSHA256       string `json:"evidence_sha256"`
	EvidenceReference    string `json:"evidence_reference"`
	Protocol             string `json:"protocol"`
	ChannelID            int    `json:"channel_id"`
	Origin               string `json:"origin"`
	Model                string `json:"model"`
	CredentialSHA256     string `json:"credential_sha256"`
	Organization         string `json:"organization"`
	BillingPolicyVersion string `json:"billing_policy_version"`
	MaxBilledInput       int    `json:"max_billed_input_tokens"`
	MaxBilledOutput      int    `json:"max_billed_output_tokens"`
}

type fundedLaneServiceConfig struct {
	Runtime            model.FundedLaneRuntimeConfig     `json:"runtime"`
	UserIDs            []int                             `json:"user_ids"`
	Providers          []FundedLaneProviderQualification `json:"providers"`
	RequestConnections int                               `json:"request_connections"`
	ControlConnections int                               `json:"control_connections"`
	Trace              bool                              `json:"trace"`
}

type fundedLaneProvider struct {
	qualification FundedLaneProviderQualification
	commitment    string
}

type fundedLaneGrantHints struct {
	loaded time.Time
	grants []model.FundedLaneV1GrantSnapshot
}

type fundedLaneGrantLoad struct {
	done   chan struct{}
	grants []model.FundedLaneV1GrantSnapshot
	err    error // Published together with grants by closing done.
}

type fundedLaneService struct {
	runtime   *model.FundedLaneRuntimeV1
	users     map[int]bool
	providers map[string]fundedLaneProvider
	pools     map[string]*sql.DB
	trace     bool
	hintsMu   sync.Mutex
	hints     map[string]fundedLaneGrantHints
	hintLoads map[string]*fundedLaneGrantLoad
}

var fundedLaneServing atomic.Pointer[fundedLaneService]
var fundedLaneConfigure sync.Mutex

func fundedLaneProviderKey(channelID int, name string) string {
	return fmt.Sprintf("%d\x00%s", channelID, name)
}

func validFundedLaneDigest(s string) bool {
	decoded, err := hex.DecodeString(s)
	return err == nil && len(decoded) == sha256.Size && strings.ToLower(s) == s && s != strings.Repeat("0", sha256.Size*2)
}

func validateFundedLaneProvider(q FundedLaneProviderQualification) (fundedLaneProvider, error) {
	if q.ID == "" || len(q.ID) > 128 || q.EvidenceReference == "" || len(q.EvidenceReference) > 1024 ||
		!validFundedLaneDigest(q.EvidenceSHA256) || !validFundedLaneDigest(q.CredentialSHA256) ||
		q.Protocol != "native-openai-text-bounded-v1" || q.ChannelID < 1 || !paidLaneSupportedModel(q.Model) ||
		q.BillingPolicyVersion == "" || q.MaxBilledInput < 1 || q.MaxBilledInput > common.MaxRequestTokens ||
		q.MaxBilledOutput < 1 || q.MaxBilledOutput > common.MaxRequestTokens {
		return fundedLaneProvider{}, model.ErrFundedLaneV1Unavailable
	}
	u, err := url.Parse(q.Origin)
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "http" && u.Scheme != "https") || u.String() != q.Origin ||
		!model.BillingAccountAdmissionUpstreamAllowed(q.Origin+"/v1/chat/completions") {
		return fundedLaneProvider{}, model.ErrFundedLaneV1Unavailable
	}
	wire, err := common.Marshal(q)
	if err != nil {
		return fundedLaneProvider{}, err
	}
	digest := sha256.Sum256(wire)
	return fundedLaneProvider{qualification: q, commitment: hex.EncodeToString(digest[:])}, nil
}

// ConfigureFundedLaneRuntime performs read-only qualification after the
// ordinary admission epoch has loaded and before handlers start. All tables,
// roles, account enrollment and funded grants are installed separately. Pools
// are independent sql.DB instances with the same pinned database/login identity.
func ConfigureFundedLaneRuntime(ctx context.Context, raw string) (func(context.Context) error, error) {
	fundedLaneConfigure.Lock()
	defer fundedLaneConfigure.Unlock()
	if fundedLaneServing.Load() != nil {
		return nil, model.ErrFundedLaneV1Unavailable
	}
	if raw == "" {
		if model.DB != nil && model.DB.Dialector.Name() == "postgres" {
			var installed bool
			if err := model.DB.WithContext(ctx).Raw("SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_namespace WHERE nspname='newapi_funded_lane_control_v1')").Scan(&installed).Error; err != nil {
				return nil, err
			}
			if installed {
				return nil, errors.New("funded lane installation requires its serving manifest")
			}
		}
		return func(context.Context) error { return nil }, nil
	}
	if len(raw) > 128<<10 || !model.BillingAccountAdmissionRuntimeEnabled() {
		return nil, model.ErrFundedLaneV1Unavailable
	}
	cfg, err := decodeFundedLaneServiceConfig(raw)
	if err != nil || len(cfg.UserIDs) == 0 || len(cfg.UserIDs) > 4096 ||
		len(cfg.Providers) == 0 || len(cfg.Providers) > 64 || cfg.RequestConnections < 2 || cfg.RequestConnections > 64 ||
		cfg.ControlConnections < 1 || cfg.ControlConnections > 8 {
		return nil, model.ErrFundedLaneV1Unavailable
	}
	s := &fundedLaneService{users: make(map[int]bool), providers: make(map[string]fundedLaneProvider),
		pools: make(map[string]*sql.DB), trace: cfg.Trace, hints: make(map[string]fundedLaneGrantHints)}
	for _, id := range cfg.UserIDs {
		if id < 1 || s.users[id] {
			return nil, model.ErrFundedLaneV1Unavailable
		}
		s.users[id] = true
	}
	for _, q := range cfg.Providers {
		p, err := validateFundedLaneProvider(q)
		if err != nil {
			return nil, err
		}
		key := fundedLaneProviderKey(q.ChannelID, q.Model)
		if _, exists := s.providers[key]; exists {
			return nil, model.ErrFundedLaneV1Unavailable
		}
		s.providers[key] = p
	}
	closePools := func() error {
		var failures []error
		for name, pool := range s.pools {
			if name != "ordinary" {
				failures = append(failures, pool.Close())
			}
		}
		return errors.Join(failures...)
	}
	openPool := func(name string, maxOpen int) (*gorm.DB, error) {
		dsn := os.Getenv("SQL_DSN")
		if dsn == "" {
			return nil, model.ErrFundedLaneV1Unavailable
		}
		db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{SkipDefaultTransaction: true, Logger: gormlogger.Discard})
		if err != nil {
			return nil, errors.New("funded lane database pool could not be opened")
		}
		pool, err := db.DB()
		if err != nil {
			return nil, err
		}
		pool.SetMaxOpenConns(maxOpen)
		pool.SetMaxIdleConns(maxOpen)
		pool.SetConnMaxLifetime(30 * time.Minute)
		s.pools[name] = pool
		return db, pool.PingContext(ctx)
	}
	requests, err := openPool("funded_requests", cfg.RequestConnections)
	if err == nil {
		s.runtime, err = model.NewFundedLaneRuntimeV1(ctx, requests, cfg.Runtime)
	}
	if err == nil {
		var maintenance *gorm.DB
		maintenance, err = openPool("funded_control", cfg.ControlConnections)
		if err == nil {
			err = s.runtime.ConfigureMaintenancePool(ctx, maintenance)
		}
	}
	if err == nil {
		for userID := range s.users {
			enrollment, checkErr := s.runtime.Enrollment(ctx, userID)
			if checkErr != nil || !enrollment.Enabled {
				err = model.ErrFundedLaneV1Unavailable
				break
			}
		}
	}
	if err != nil {
		_ = closePools()
		return nil, err
	}
	ordinary, err := model.DB.DB()
	if err != nil {
		_ = closePools()
		return nil, err
	}
	s.pools["ordinary"] = ordinary
	fundedLaneServing.Store(s)
	var stopOnce sync.Once
	var stopErr error
	return func(stop context.Context) error {
		if stop == nil || stop.Err() != nil {
			return errors.New("funded lane drain has no active budget")
		}
		// The application invokes this only after HTTP and owned workers join.
		stopOnce.Do(func() {
			fundedLaneServing.CompareAndSwap(s, nil)
			stopErr = closePools()
		})
		return stopErr
	}, nil
}

// Called after the same authenticated native ingress pin. Escrow is not added
// back to ordinary Key quota. Identity/status/expiry/IP/group checks have
// already succeeded; the subsequent lane reserve still proves available funds.
func FundedLaneUsesEscrow(c *gin.Context) bool {
	s := fundedLaneServing.Load()
	if s == nil || c == nil || !s.users[c.GetInt("id")] {
		return false
	}
	pin, apiErr := checkedBillingAdmissionIngress(c)
	if apiErr != nil || pin == nil || !pin.policy.Enabled || pin.unlimited || pin.tokenID < 1 {
		return false
	}
	if billingAdmissionReadOnlyRequest(c) {
		return true
	}
	return pin.original != nil && pin.path == "/v1/chat/completions" && pin.requestID != ""
}

func (s *fundedLaneService) grantHints(ctx context.Context, userID, tokenID int, fingerprint string) ([]model.FundedLaneV1GrantSnapshot, error) {
	return s.loadGrantHints(ctx, userID, tokenID, fingerprint, s.runtime.ActiveGrants)
}

// loadGrantHints joins only an identical selection-hint refresh. The leader
// performs its read inline with its own context; other callers may stop waiting
// independently. No detached work or automatic retry survives that read.
func (s *fundedLaneService) loadGrantHints(ctx context.Context, userID, tokenID int, fingerprint string,
	load func(context.Context, int, int, string) ([]model.FundedLaneV1GrantSnapshot, error)) ([]model.FundedLaneV1GrantSnapshot, error) {
	if ctx == nil || load == nil {
		return nil, model.ErrFundedLaneV1Unavailable
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := fmt.Sprintf("%d:%d:%s", userID, tokenID, fingerprint)
	// A short, bounded identity cache contains only selection hints. Every
	// mutation/dispatch independently verifies the current grant and authorization.
	s.hintsMu.Lock()
	if h, ok := s.hints[key]; ok && time.Since(h.loaded) < time.Second {
		s.hintsMu.Unlock()
		return h.grants, nil
	}
	if pending, ok := s.hintLoads[key]; ok {
		s.hintsMu.Unlock()
		select {
		case <-pending.done:
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return pending.grants, pending.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if s.hintLoads == nil {
		s.hintLoads = make(map[string]*fundedLaneGrantLoad)
	}
	pending := &fundedLaneGrantLoad{done: make(chan struct{}), err: model.ErrFundedLaneV1Unavailable}
	s.hintLoads[key] = pending
	s.hintsMu.Unlock()
	defer func() {
		s.hintsMu.Lock()
		defer s.hintsMu.Unlock()
		delete(s.hintLoads, key)
		if pending.err == nil {
			if s.hints == nil {
				s.hints = make(map[string]fundedLaneGrantHints)
			}
			if len(s.hints) >= 4096 {
				clear(s.hints)
			}
			s.hints[key] = fundedLaneGrantHints{loaded: time.Now(), grants: pending.grants}
		}
		// A panicking loader still releases this flight's waiters with the
		// default failure; the panic itself remains on the leader's stack.
		close(pending.done)
	}()
	grants, err := load(ctx, userID, tokenID, fingerprint)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		pending.err = err
		return nil, err
	}
	pending.grants, pending.err = grants, nil
	return grants, nil
}

func StartFundedLaneRuntimeWorkers(group *lifecycle.Group) {
	s := fundedLaneServing.Load()
	if s == nil || group == nil {
		return
	}
	group.Go("funded-lane-recovery", func(schedule, work context.Context) {
		after := ""
		lifecycle.Periodic(schedule, work, func() time.Duration { return time.Second }, false, func(ctx context.Context) {
			bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			owners, err := s.runtime.RecoveryOwners(bounded, after, 64)
			if err != nil {
				common.SysError("funded lane recovery scan remains pending")
				return
			}
			for _, owner := range owners {
				after = owner.Owner.RequestID
				if owner.State != "lane_observed_v1" {
					continue
				}
				// No usage guessing, refund on expiry, or provider replay. A prior
				// native Observe commit is the sole automatic settlement authority.
				if _, err := s.runtime.RecoverSettlement(bounded, owner.Owner); err != nil {
					common.SysError("funded lane original settlement remains pending")
				}
			}
			if len(owners) < 64 {
				after = ""
			}
		})
	})
	group.Go("funded-lane-statistics", func(schedule, work context.Context) {
		lifecycle.Periodic(schedule, work, func() time.Duration { return time.Second }, true, func(ctx context.Context) {
			bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			for range 8 {
				count, err := s.runtime.ProjectStatistics(bounded, 32)
				if err != nil {
					common.SysError("funded lane statistics projection remains pending")
					return
				}
				if count == 0 {
					return
				}
			}
		})
	})
	group.Go("funded-lane-usage-logs", func(schedule, work context.Context) {
		lifecycle.Periodic(schedule, work, func() time.Duration { return time.Second }, true, func(ctx context.Context) {
			bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			for range 8 {
				count, err := s.runtime.ReconcileUsageLogs(bounded, 64)
				if err != nil {
					common.SysError(common.LogText("funded lane usage log reconciliation remains pending: processed=%d %s", count, err.Error()))
					return
				}
				if count == 0 {
					return
				}
			}
		})
	})
	if s.trace {
		group.Go("funded-lane-pool-observation", func(schedule, work context.Context) {
			lifecycle.Periodic(schedule, work, func() time.Duration { return time.Second }, true, func(context.Context) {
				for name, pool := range s.pools {
					v := pool.Stats()
					report := map[string]any{"schema": "funded-lanes-pool-v1", "sample_wall_ns": time.Now().UnixNano(),
						"pool_name": name, "pool_identity": fmt.Sprintf("%p", pool), "max_open": v.MaxOpenConnections,
						"in_use": v.InUse, "idle": v.Idle, "wait_count": v.WaitCount, "wait_duration_ns": v.WaitDuration.Nanoseconds()}
					if wire, err := common.Marshal(report); err == nil {
						common.SysLog("funded_lane_pool " + string(wire))
					}
				}
			})
		})
	}
}
