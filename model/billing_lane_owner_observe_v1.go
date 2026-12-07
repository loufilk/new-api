package model

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const billingLaneV1NativeUsageEvidence = "native_openai_chat_buffered_v1"
const billingLaneV1NativeSSEUsageEvidence = "native_openai_chat_sse_v1"

type billingLaneV1UsageKind uint8

const (
	billingLaneV1BufferedUsage billingLaneV1UsageKind = iota + 1
	billingLaneV1SSEUsage
)

func (k billingLaneV1UsageKind) name() (string, error) {
	switch k {
	case billingLaneV1BufferedUsage:
		return billingLaneV1NativeUsageEvidence, nil
	case billingLaneV1SSEUsage:
		return billingLaneV1NativeSSEUsageEvidence, nil
	default:
		return "", errBillingLaneV1Owner
	}
}

func billingLaneV1StoredUsageKind(name string) (billingLaneV1UsageKind, error) {
	switch name {
	case billingLaneV1NativeUsageEvidence:
		return billingLaneV1BufferedUsage, nil
	case billingLaneV1NativeSSEUsageEvidence:
		return billingLaneV1SSEUsage, nil
	default:
		return 0, errBillingLaneV1Owner
	}
}

// Closed lab proof only. A future service must construct this only from its
// own one-shot transport's complete native buffered response (not a client,
// statistic, retry, body received from the wrong request, or local estimate).
// Neither digest alone is provenance. No runtime service/store constructor or
// ingress is wired here. Raw command, Key, prompt and response are never stored.
type billingLaneV1TerminalUsageProof struct {
	OutboundDigest         [sha256.Size]byte
	TerminalResponseDigest [sha256.Size]byte
	PromptTokens           int
	CompletionTokens       int
	TotalTokens            int
}

type billingLaneV1UsageEvidence struct {
	RequestID              string `gorm:"primaryKey"`
	ProofKind              string
	QuoteDigest            string
	OutboundDigest         string
	TerminalResponseDigest string
	PromptTokens           int
	CompletionTokens       int
	TotalTokens            int
	ReservedQuota          int
	RoundedQuotaDecimal    string
	ReviewReason           string
}

// Price from frozen quote and native counts, never from a caller's actual
// quota or a later price. The existing text policy is half away from zero and
// at least one for an authoritative nonempty prompt. Above the int32 domain,
// keep the complete exact rounded decimal in immutable evidence and deliberately
// write 0 as a REVIEW-ONLY unrepresentable sentinel, never a free request.
func planBillingLaneV1UsageEvidence(ref PaidLaneV1OwnerRef, quote paidlanequote.Quote, proof billingLaneV1TerminalUsageProof) (billingLaneV1UsageEvidence, int, error) {
	return planBillingLaneV1UsageEvidenceKind(ref, quote, proof, billingLaneV1BufferedUsage)
}

// Only the private native SSE custody selects the new kind. The public lab
// Observe contract remains buffered; historical settlement decodes the exact
// persisted kind rather than silently treating identical counts as a replay.
func planBillingLaneV1UsageEvidenceKind(ref PaidLaneV1OwnerRef, quote paidlanequote.Quote, proof billingLaneV1TerminalUsageProof, kind billingLaneV1UsageKind) (billingLaneV1UsageEvidence, int, error) {
	name, kindErr := kind.name()
	if kindErr != nil {
		return billingLaneV1UsageEvidence{}, 0, kindErr
	}
	if !ref.valid() || proof.OutboundDigest == [sha256.Size]byte{} || proof.OutboundDigest != quote.OutboundDigest ||
		proof.TerminalResponseDigest == [sha256.Size]byte{} || proof.PromptTokens < 1 || proof.PromptTokens > common.MaxQuota ||
		proof.CompletionTokens < 0 || proof.TotalTokens > common.MaxQuota || proof.TotalTokens < proof.PromptTokens ||
		proof.TotalTokens-proof.PromptTokens != proof.CompletionTokens {
		return billingLaneV1UsageEvidence{}, 0, errBillingLaneV1Owner
	}
	_, digest, err := paidlanequote.Canonical(quote)
	if err != nil || digest != ref.QuoteDigest {
		return billingLaneV1UsageEvidence{}, 0, errBillingLaneV1Owner
	}
	amount := decimal.NewFromInt(int64(proof.PromptTokens)).Add(decimal.NewFromInt(int64(proof.CompletionTokens)).
		Mul(decimal.NewFromFloat(quote.CompletionRatio))).Mul(decimal.NewFromFloat(quote.ModelRatio)).Mul(decimal.NewFromFloat(quote.GroupRatio))
	rounded := amount.Round(0)
	if rounded.IsZero() {
		rounded = decimal.NewFromInt(1)
	}
	e := billingLaneV1UsageEvidence{RequestID: ref.RequestID, ProofKind: name,
		QuoteDigest: hex.EncodeToString(ref.QuoteDigest[:]), OutboundDigest: hex.EncodeToString(proof.OutboundDigest[:]),
		TerminalResponseDigest: hex.EncodeToString(proof.TerminalResponseDigest[:]), PromptTokens: proof.PromptTokens,
		CompletionTokens: proof.CompletionTokens, TotalTokens: proof.TotalTokens, ReservedQuota: ref.Reserved, RoundedQuotaDecimal: rounded.StringFixed(0)}
	if rounded.GreaterThan(decimal.NewFromInt(common.MaxQuota)) {
		e.ReviewReason = "quota_domain_overflow"
		return e, 0, nil
	}
	actual, err := common.QuotaFromDecimalStrict(rounded)
	if err != nil || actual < 1 {
		return billingLaneV1UsageEvidence{}, 0, errBillingLaneV1Plan
	}
	switch {
	case actual > ref.Reserved:
		e.ReviewReason = "reserved_quota_exceeded"
	case proof.CompletionTokens > quote.OutputLimit:
		e.ReviewReason = "output_limit_exceeded"
	}
	return e, actual, nil
}

// Observe and immutable evidence are atomic in the caller's PG transaction.
// The receipt remains PREPARED (Committed=false); no wallet/Key, grant cap,
// projection, settlement, refresh or dispatch is performed here. Stored
// historical outcomes can be read back without consulting current authority.
func observeBillingLaneV1TerminalUsageTx(tx *gorm.DB, cap billingLaneV1LabCapability, ref PaidLaneV1OwnerRef, proof billingLaneV1TerminalUsageProof) (PaidLaneV1Receipt, error) {
	return observeBillingLaneV1TerminalUsageKindTx(tx, cap, ref, proof, billingLaneV1BufferedUsage)
}

func observeBillingLaneV1TerminalUsageKindTx(tx *gorm.DB, cap billingLaneV1LabCapability, ref PaidLaneV1OwnerRef, proof billingLaneV1TerminalUsageProof, kind billingLaneV1UsageKind) (PaidLaneV1Receipt, error) {
	if err := requireBillingLaneV1OwnerFixtureTx(tx, cap); err != nil {
		return PaidLaneV1Receipt{}, err
	}
	if !ref.valid() {
		return PaidLaneV1Receipt{}, errBillingLaneV1Owner
	}
	binding := ref.binding()
	var receipt PaidLaneV1Receipt
	err := withBillingLaneV1Savepoint(tx, func(inner *gorm.DB) error {
		fresh := func() *gorm.DB { return inner.Session(&gorm.Session{NewDB: true}) }
		owner, err := lockBillingLaneV1OwnerTx(inner, ref.RequestID, binding)
		if err != nil {
			return err
		}
		receipt, err = paidLaneV1ReceiptFromOwner(ref, owner, true)
		if err != nil {
			return err
		}
		quote, err := paidlanequote.Decode(receipt.Quote)
		if err != nil {
			return errBillingLaneV1Owner
		}
		evidence, actual, err := planBillingLaneV1UsageEvidenceKind(ref, quote, proof, kind)
		if err != nil {
			return err
		}
		grant, err := lockBillingLaneV1GrantTx(inner, binding)
		if err != nil {
			return err
		}
		// No lease/liveness/current User/Key/group check for previously sent work.
		// Stop/credential rotation cannot deprive a measured original owner of
		// its evidence, and expiry is never non-delivery or refundable funds proof.
		nextState := "lane_observed_v1"
		if evidence.ReviewReason != "" {
			nextState = "lane_review_v1"
		}
		switch owner.State {
		case "lane_observed_v1", "lane_review_v1", "lane_settled_v1":
			var stored billingLaneV1UsageEvidence
			if err = fresh().Table("public.billing_lane_usage_evidence_v1").Where("request_id=?", ref.RequestID).Take(&stored).Error; err != nil {
				return err
			}
			if stored != evidence || owner.ActualQuota != actual || (owner.State != nextState && !(nextState == "lane_observed_v1" && owner.State == "lane_settled_v1")) {
				return errBillingLaneV1Owner
			}
			if owner.State != "lane_settled_v1" && (grant.Held < ref.Reserved || grant.OpenRequests < 1) {
				return errBillingLaneV1Plan
			}
			return nil // exact evidence only; same charge with different proof conflicts
		case "lane_dispatched_v1", "lane_unknown_v1":
			if grant.Held < ref.Reserved || grant.OpenRequests < 1 || owner.ActualQuota != 0 {
				return errBillingLaneV1Plan
			}
		default:
			return errBillingLaneV1Owner // held/refunded are NOT proof of a sent request
		}
		owner.Quote = receipt.Quote
		plan, err := planBillingLaneV1Event(grant, owner, billingLaneV1Event{Action: laneV1Observe, RequestID: ref.RequestID, Binding: binding, QuoteDigest: ref.QuoteDigest, Actual: actual})
		if err != nil || !plan.Changed || plan.Grant != grant || plan.DispatchRecorded {
			return errBillingLaneV1Plan
		}
		// The decimal overflow/output-bound conditions are independent of quota
		// cap alone. They only make the pure observe transition more conservative.
		if nextState == "lane_review_v1" && plan.Owner.State == "lane_observed_v1" {
			plan.Owner.State = nextState
		}
		if plan.Owner.State != nextState {
			return errBillingLaneV1Plan
		}
		if err = fresh().Table("public.billing_lane_usage_evidence_v1").Create(&evidence).Error; err != nil {
			return err
		}
		changed := fresh().Table("public.billing_finalizations").
			Where("request_id=? AND source=? AND state=? AND actual_quota=0", ref.RequestID, billingLaneV1Source, owner.State).
			Where("lane_id_v1=? AND lane_epoch_v1=? AND lane_generation_v1=?", binding.LaneID, binding.Epoch, binding.Generation).
			Updates(map[string]any{"state": nextState, "actual_quota": actual, "updated_at": gorm.Expr("floor(extract(epoch FROM clock_timestamp()))::bigint")})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return errBillingLaneV1Plan
		}
		receipt, err = paidLaneV1ReceiptFromOwner(ref, plan.Owner, false)
		return err
	})
	if err != nil {
		return PaidLaneV1Receipt{}, err
	}
	return receipt, nil
}
