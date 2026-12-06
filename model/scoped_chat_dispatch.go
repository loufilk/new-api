package model

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrScopedChatClaimUnavailable   = errors.New("scoped Chat claim unavailable")
	ErrScopedChatClaimConflict      = errors.New("scoped Chat claim identity or state conflict")
	ErrScopedChatClaimCommitUnknown = errors.New("scoped Chat commit outcome unknown; do not dispatch or refund")
)

// No exported factory, runtime activation or production caller. The separate
// isolated writer factory pins its native database/role/lifetime, not routing.
type ScopedChatClaimStore struct {
	db          *gorm.DB
	checkTx     func(*gorm.DB) error
	writerAlive func() bool
}

// Internal adapter input, never an API payload. Public attempt booleans cannot
// reconstruct its private fresh original-reservation acknowledgment.
type ScopedChatClaimInput struct {
	ReservationAttempt                           BillingReservationAttempt
	Owner                                        BillingFinalization
	TokenRevision, UserRevision, UserAuthVersion int64
	ClientIP                                     string
	Quote                                        paidlanequote.Quote
	TargetDigest                                 [sha256.Size]byte
	Recovery                                     BillingSettlementRecovery
}

type scopedChatDispatchRow struct {
	RequestID                                                          string `gorm:"primaryKey"`
	AttemptID, OwnerDigest                                             string
	TokenRevision, UserRevision, UserAuthVersion                       int64
	QuoteJSON, QuoteDigest, OutboundDigest, TargetDigest, RecoveryJSON string
	State, ResponseDigest                                              string
	PromptTokens, CompletionTokens, TotalTokens, ActualQuota           int
	RoundedQuota, ReviewReason                                         string
}

type scopedChatCommittedState struct {
	store         *ScopedChatClaimStore
	row           scopedChatDispatchRow
	owner         BillingFinalization
	receiver      *scopedChatReservationReceiver
	consumed      atomic.Bool
	terminalActor atomic.Pointer[scopedChatTerminalActor]
}

type ScopedChatCommittedClaim struct{ state *scopedChatCommittedState }

func (*ScopedChatCommittedClaim) String() string   { return "[scoped Chat committed claim]" }
func (*ScopedChatCommittedClaim) GoString() string { return "[scoped Chat committed claim]" }
func (*ScopedChatCommittedClaim) Format(s fmt.State, _ rune) {
	_, _ = s.Write([]byte("[scoped Chat committed claim]"))
}

// Only the original private invocation may consume this claim. Once matched,
// burn before checking mutable wire digests or writer status. Foreign contexts
// cannot burn another request's claim. Copies share the same bit. This is not
// evidence that delivery happened or an old-writer egress fence.
func (c *ScopedChatCommittedClaim) Consume(ctx context.Context, outbound, target [sha256.Size]byte) error {
	if c == nil || c.state == nil {
		return ErrScopedChatClaimUnavailable
	}
	s := c.state.store
	if c.state.receiver == nil || c.state.receiver.store != s || !c.state.receiver.sameInvocation(ctx) {
		return ErrScopedChatClaimConflict
	}
	if !c.state.consumed.CompareAndSwap(false, true) {
		return ErrScopedChatClaimUnavailable
	}
	if s == nil || s.writerAlive == nil || !s.writerAlive() || outbound == [sha256.Size]byte{} || target == [sha256.Size]byte{} ||
		c.state.row.OutboundDigest != hex.EncodeToString(outbound[:]) || c.state.row.TargetDigest != hex.EncodeToString(target[:]) {
		return ErrScopedChatClaimConflict
	}
	c.state.terminalActor.Store(&scopedChatTerminalActor{claim: c.state})
	return nil
}

func (s *ScopedChatClaimStore) validate(ctx context.Context) error {
	if ctx == nil || s == nil || s.checkTx == nil || s.writerAlive == nil || !s.writerAlive() || s.db == nil || s.db.Config == nil || s.db.Statement == nil ||
		s.db.Dialector == nil || s.db.Dialector.Name() != "postgres" || s.db.DryRun || s.db.Error != nil || s.db.DisableNestedTransaction {
		return ErrScopedChatClaimUnavailable
	}
	if pool, ok := s.db.Statement.ConnPool.(*sql.DB); !ok || pool == nil {
		return ErrScopedChatClaimUnavailable
	}
	return ctx.Err()
}

func scopedChatOwnerDigest(r BillingFinalization) (string, error) {
	if err := r.validate(); err != nil {
		return "", err
	}
	identity := struct {
		RequestID                                                               string
		UserID                                                                  int
		Source                                                                  string
		TokenID                                                                 int
		TokenFingerprint                                                        string
		SourceHeld, TokenHeld, PreConsumed, Paid, Bonus, Reward, SubscriptionID int
		SubscriptionPeriod                                                      int64
	}{r.RequestID, r.UserID, r.Source, r.TokenID, r.TokenFingerprint, r.SourceHeld, r.TokenHeld, r.PreConsumed, r.Paid, r.Bonus, r.Reward, r.SubscriptionID, r.SubscriptionPeriod}
	raw, err := common.Marshal(identity)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:]), nil
}

func prepareScopedChatClaim(in ScopedChatClaimInput) (scopedChatDispatchRow, error) {
	ownerDigest, err := scopedChatOwnerDigest(in.Owner)
	if err != nil || in.Owner.State != BillingHeld || in.Owner.Source != "wallet" || in.Owner.TokenID <= 0 || len(in.Owner.TokenFingerprint) != 64 ||
		in.Owner.SourceHeld <= 0 || in.Owner.SourceHeld != in.Owner.TokenHeld || in.Owner.SourceHeld != in.Owner.PreConsumed ||
		in.TokenRevision <= 0 || in.UserRevision <= 0 || in.UserAuthVersion <= 0 || in.TargetDigest == [sha256.Size]byte{} ||
		in.Recovery.validate(in.Owner) != nil || in.Recovery.ChannelID != in.Quote.ChannelID {
		return scopedChatDispatchRow{}, ErrScopedChatClaimConflict
	}
	quote, digest, err := paidlanequote.Canonical(in.Quote)
	if err != nil || len(quote) > 8192 || in.Quote.OutputLimit > common.MaxRequestTokens {
		return scopedChatDispatchRow{}, ErrScopedChatClaimConflict
	}
	recovery, err := common.Marshal(in.Recovery)
	if err != nil {
		return scopedChatDispatchRow{}, err
	}
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return scopedChatDispatchRow{}, err
	}
	return scopedChatDispatchRow{RequestID: in.Owner.RequestID, AttemptID: hex.EncodeToString(nonce[:]), OwnerDigest: ownerDigest,
		TokenRevision: in.TokenRevision, UserRevision: in.UserRevision, UserAuthVersion: in.UserAuthVersion,
		QuoteJSON: string(quote), QuoteDigest: hex.EncodeToString(digest[:]), OutboundDigest: hex.EncodeToString(in.Quote.OutboundDigest[:]),
		TargetDigest: hex.EncodeToString(in.TargetDigest[:]), RecoveryJSON: string(recovery), State: "claimed"}, nil
}

// No new debit or owner. Requires the exact fresh ACK from the original native
// PG reservation call on this pool. Held readback and a copied public DTO cannot
// create that ACK. Only fresh outer COMMIT can mint the one-use capability.
func (s *ScopedChatClaimStore) Claim(ctx context.Context, in ScopedChatClaimInput) (*ScopedChatCommittedClaim, error) {
	fresh := in.ReservationAttempt.scopedChatFreshAck
	if !fresh.consume(ctx, s, in) {
		return nil, ErrScopedChatClaimConflict
	}
	if err := s.validate(ctx); err != nil {
		return nil, err
	}
	row, err := prepareScopedChatClaim(in)
	if err != nil {
		return nil, err
	}
	prepared := false
	err = s.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		if err := s.checkTx(tx); err != nil {
			return err
		}
		authority, err := lockBillingLaneV1GroupAuthorityTx(tx)
		if err != nil {
			return err
		}
		if authority.version != in.Quote.GroupConfigVersion {
			return ErrGroupConfigChanged
		}
		var owner BillingFinalization
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Table("public.billing_finalizations").Where("request_id=?", row.RequestID).Take(&owner).Error; err != nil {
			return err
		}
		if !sameBillingIdentity(owner, in.Owner) || owner.State != BillingHeld || owner.ActualQuota != 0 || owner.SettlementRecovery != "" || owner.TaskID != 0 || owner.TaskPublicID != "" {
			return ErrScopedChatClaimConflict
		}
		var user User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Table("public.users").Where("id=?", owner.UserID).Take(&user).Error; err != nil {
			return err
		}
		var token Token
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Table("public.tokens").Where("id=?", owner.TokenID).Take(&token).Error; err != nil {
			return err
		}
		var now int64
		if err := tx.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error; err != nil {
			return err
		}
		if err := validateScopedChatCurrentAuthority(in, user, token, now); err != nil {
			return err
		}
		if err := tx.Table("public.scoped_chat_dispatches_v1").Create(&row).Error; err != nil {
			return err
		}
		changed := tx.Table("public.billing_finalizations").Where("request_id=? AND state=?", row.RequestID, BillingHeld).
			Updates(map[string]any{"state": BillingDeliveryUnknown, "last_error_code": "scoped_dispatch_claimed", "last_error_class": billingRefundReview, "next_retry_at": 0})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return ErrScopedChatClaimConflict
		}
		if !s.writerAlive() {
			return ErrScopedChatClaimUnavailable
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		prepared = true
		return nil
	})
	if err != nil {
		if prepared {
			return nil, errors.Join(ErrScopedChatClaimCommitUnknown, err)
		}
		return nil, err
	}
	if !s.writerAlive() {
		return nil, ErrScopedChatClaimCommitUnknown
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(ErrScopedChatClaimCommitUnknown, err)
	}
	return &ScopedChatCommittedClaim{state: &scopedChatCommittedState{store: s, row: row, owner: in.Owner, receiver: fresh.receiver}}, nil
}

func validateScopedChatCurrentAuthority(in ScopedChatClaimInput, user User, token Token, now int64) error {
	if now <= 0 || user.Id != in.Owner.UserID || user.DeletedAt.Valid || user.Status != common.UserStatusEnabled || user.CacheRevision != in.UserRevision || user.AuthVersion != in.UserAuthVersion ||
		token.Id != in.Owner.TokenID || token.UserId != in.Owner.UserID || token.DeletedAt.Valid || token.CacheRevision != in.TokenRevision || token.Status != common.TokenStatusEnabled || token.UnlimitedQuota ||
		token.ExpiredTime != -1 && token.ExpiredTime <= now || token.RemainQuota < 0 || token.SmartRouting || token.CrossGroupRetry || strings.TrimSpace(token.AutoGroups) != "" ||
		token.Group == "" || token.Group == "auto" || token.Group != in.Quote.Group || BillingTokenFingerprint(token.Key) != in.Owner.TokenFingerprint ||
		!billingLaneV1IPAllowed(token, in.ClientIP) || token.ModelLimitsEnabled && !token.GetModelLimitsMap()[in.Quote.Model] {
		return ErrTokenInvalid
	}
	return nil
}

// Only a complete plain-native terminal from the same one-shot consumer may
// supply these facts. Digests alone are not a transport provenance proof.
type scopedChatTerminalUsage struct {
	ResponseDigest                              [sha256.Size]byte
	PromptTokens, CompletionTokens, TotalTokens int
}
type scopedChatObservation struct {
	ActualQuota              int
	ReviewRequired, Replayed bool
}

func planScopedChatObservation(row scopedChatDispatchRow, owner BillingFinalization, usage scopedChatTerminalUsage) (scopedChatDispatchRow, error) {
	quote, err := paidlanequote.Decode([]byte(row.QuoteJSON))
	if err != nil || usage.ResponseDigest == [sha256.Size]byte{} || usage.PromptTokens <= 0 || usage.PromptTokens > common.MaxQuota || usage.CompletionTokens < 0 ||
		usage.TotalTokens > common.MaxQuota || usage.TotalTokens < usage.PromptTokens || usage.TotalTokens-usage.PromptTokens != usage.CompletionTokens {
		return scopedChatDispatchRow{}, ErrScopedChatClaimConflict
	}
	// Exact simple no-cache/no-tools/no-modalities legacy-ratio subset of
	// service.calculateTextQuotaSummary, NOT preconsume or expression pricing.
	ratio := decimal.NewFromFloat(quote.ModelRatio).Mul(decimal.NewFromFloat(quote.GroupRatio))
	amount := decimal.NewFromInt(int64(usage.PromptTokens)).Add(decimal.NewFromInt(int64(usage.CompletionTokens)).Mul(decimal.NewFromFloat(quote.CompletionRatio))).Mul(ratio)
	rounded := amount.Round(0)
	if rounded.IsZero() {
		rounded = decimal.NewFromInt(1)
	}
	row.State = "observed"
	row.ResponseDigest = hex.EncodeToString(usage.ResponseDigest[:])
	row.PromptTokens, row.CompletionTokens, row.TotalTokens = usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens
	row.RoundedQuota = rounded.StringFixed(0)
	actual, clamp := common.QuotaFromDecimalChecked(amount)
	if clamp != nil {
		row.ReviewReason = "quota_domain_overflow"
	} else {
		row.ActualQuota = max(actual, 1)
		if row.ActualQuota > owner.SourceHeld {
			row.ReviewReason = "reserved_quota_exceeded"
		}
	}
	if row.ReviewReason == "" && usage.CompletionTokens > quote.OutputLimit {
		row.ReviewReason = "output_limit_exceeded"
	}
	return row, nil
}

func scopedChatObservationOwnerState(row scopedChatDispatchRow) (string, int, string) {
	if row.ReviewReason != "" {
		return BillingDeliveryUnknown, 0, ""
	}
	return BillingSettlementReview, row.ActualQuota, row.RecoveryJSON
}

// Internal source-only entry accepts only a bound opaque terminal actor, not a
// consumed send permit and free scalar counts. Relay/channel cannot construct
// its model-side envelope; no actual transport proof/caller crosses here yet.
// Terminal usage and original owner state commit atomically. Manual exceptions
// ALWAYS leave the financial owner delivery-unknown, where old Refund and
// Settle(0) reject. Zero overflow is journal evidence, never a free settlement.
// Only bounded actual usage admits the existing original-source recovery worker.
func (s *ScopedChatClaimStore) observeOwnedTerminal(ctx context.Context, claim *ScopedChatCommittedClaim, terminal *scopedChatOwnedTerminal) (scopedChatObservation, error) {
	usage, ok := terminal.take(ctx, s, claim)
	if !ok {
		return scopedChatObservation{}, ErrScopedChatClaimConflict
	}
	if err := s.validate(ctx); err != nil {
		return scopedChatObservation{}, err
	}
	original := claim.state
	desired, err := planScopedChatObservation(original.row, original.owner, usage)
	if err != nil {
		return scopedChatObservation{}, err
	}
	var result scopedChatObservation
	prepared := false
	opener := s.db.Session(&gorm.Session{NewDB: true, Context: ctx})
	openerPool := s.mainRecoveryOpenerPool(opener)
	err = opener.Transaction(func(tx *gorm.DB) error {
		if err := s.checkTx(tx); err != nil {
			return err
		}
		var owner BillingFinalization
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Table("public.billing_finalizations").Where("request_id=?", desired.RequestID).Take(&owner).Error; err != nil {
			return err
		}
		if !sameBillingIdentity(owner, original.owner) {
			return ErrScopedChatClaimConflict
		}
		var stored scopedChatDispatchRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Table("public.scoped_chat_dispatches_v1").Where("request_id=?", desired.RequestID).Take(&stored).Error; err != nil {
			return err
		}
		var recoveryPool *sql.DB
		if desired.ReviewReason == "" {
			if stored.ReviewReason == scopedChatRecoveryAuthorityUnqualified {
				// An existing manual observation is immutable; later configuration
				// must not promote it into executable ordinary settlement.
				holdScopedChatUnqualifiedRecovery(&desired)
			} else {
				var err error
				recoveryPool, err = s.qualifyMainRecoveryTx(tx, openerPool)
				if err != nil {
					return err
				}
				if recoveryPool == nil {
					holdScopedChatUnqualifiedRecovery(&desired)
				}
			}
		}
		state, actual, recovery := scopedChatObservationOwnerState(desired)
		result = scopedChatObservation{ActualQuota: desired.ActualQuota, ReviewRequired: desired.ReviewReason != ""}
		if stored == desired && (owner.State == state || desired.ReviewReason == "" && owner.State == BillingSettled) && owner.ActualQuota == actual && owner.SettlementRecovery == recovery {
			result.Replayed = true
			return nil
		}
		if stored != original.row || owner.State != BillingDeliveryUnknown {
			return ErrScopedChatClaimConflict
		}
		changedJournal := tx.Table("public.scoped_chat_dispatches_v1").Where("request_id=? AND state=?", desired.RequestID, "claimed").Select("*").Updates(&desired)
		if changedJournal.Error != nil {
			return changedJournal.Error
		}
		if changedJournal.RowsAffected != 1 {
			return ErrScopedChatClaimConflict
		}
		updates := map[string]any{"state": state, "actual_quota": actual, "settlement_recovery": recovery, "last_error_code": desired.ReviewReason,
			"last_error_class": billingRefundReview, "next_retry_at": 0, "escalated_at": common.GetTimestamp()}
		if desired.ReviewReason == "" {
			updates["last_error_code"] = "settlement_unconfirmed"
			updates["last_error_class"] = billingRefundRetryable
			updates["next_retry_at"] = common.GetTimestamp() + 10
			updates["escalated_at"] = 0
		}
		changed := tx.Table("public.billing_finalizations").Where("request_id=? AND state=?", desired.RequestID, BillingDeliveryUnknown).Updates(updates)
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return ErrScopedChatClaimConflict
		}
		if !s.writerAlive() || (recoveryPool != nil && s.mainRecoveryPool() != recoveryPool) {
			// A detected root/pool switch aborts executable publication. This
			// check is not a synchronization guarantee for mutable globals.
			return ErrScopedChatClaimUnavailable
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		prepared = true
		return nil
	})
	if err != nil {
		if prepared {
			return scopedChatObservation{}, errors.Join(ErrScopedChatClaimCommitUnknown, err)
		}
		return scopedChatObservation{}, err
	}
	if !s.writerAlive() {
		return scopedChatObservation{}, ErrScopedChatClaimCommitUnknown
	}
	if err := ctx.Err(); err != nil {
		return scopedChatObservation{}, errors.Join(ErrScopedChatClaimCommitUnknown, err)
	}
	return result, nil
}
