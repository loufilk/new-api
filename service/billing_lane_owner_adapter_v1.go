package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// SEALED service seam, not a funding source or BillingSettler implementation.
// No production constructor, port implementation, flag, endpoint or caller is
// registered. Ordinary BillingSession and its recovery workers are unchanged.
// In particular, generic Refund()/Shares() and legacy counter fallbacks must
// never operate on this owner. SQL seals MUST remain until all adapters exist.
var errPaidLaneAdapter = errors.New("sealed paid-lane request requires reconciliation or is unsupported")
var paidLaneIdentifier = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var paidLaneFingerprint = regexp.MustCompile(`^[a-f0-9]{64}$`)

// This is an adapter DTO, not a second database owner or a usable credential.
// The future model adapter must compare every field against the SAME original
// billing_finalizations.request_id and the grant, under owner -> grant locks.
type paidLaneOwnerRef struct {
	RequestID, LaneID              string
	Epoch, Generation              int64
	UserID, TokenID                int
	TokenFingerprint               string
	TokenRevision, UserAuthVersion int64
	UserRevision                   int64
	QuoteDigest                    [sha256.Size]byte
	Reserved                       int
}

func (r paidLaneOwnerRef) valid() bool {
	return paidLaneIdentifier.MatchString(r.RequestID) && paidLaneIdentifier.MatchString(r.LaneID) &&
		r.Epoch > 0 && r.Generation > 0 && r.UserID > 0 && r.TokenID > 0 &&
		r.TokenRevision > 0 && r.UserAuthVersion > 0 && r.UserRevision > 0 &&
		paidLaneFingerprint.MatchString(r.TokenFingerprint) && r.QuoteDigest != [sha256.Size]byte{} &&
		r.Reserved > 0 && r.Reserved <= common.MaxQuota
}

// All values come from the original server quote, never the current price map.
// This deliberately rejects expressions, fixed prices, tools, cache and
// conversion paths. A later protocol needs its own trusted usage/price proof.
type paidLaneTextQuote paidlanequote.Quote

func (q paidLaneTextQuote) digest() ([sha256.Size]byte, error) {
	_, digest, err := paidlanequote.Canonical(paidlanequote.Quote(q))
	if err != nil {
		return [sha256.Size]byte{}, errPaidLaneAdapter
	}
	return digest, nil
}

// The transaction-owning port is absent by design. Its successful return means
// COMMIT acknowledged, not a prepared in-transaction plan. An error (including
// COMMIT ambiguity) grants no send permission and no legacy billing fallback.
// Settle MUST atomically persist a uniquely keyed financial counter event with
// the terminal owner/grant. ClickHouse/usage logs cannot supply that proof.
type paidLaneOwnerPort interface {
	apply(context.Context, paidLaneOwnerEvent) (paidLaneOwnerAck, error)
}

type paidLaneOwnerEvent struct {
	Owner  paidLaneOwnerRef
	Action string
	Actual int // only observe; computed from certified usage + original quote
}

type paidLaneOwnerAck struct {
	Owner                  paidLaneOwnerRef
	State                  string
	Actual                 int
	FreshDispatchCommitted bool   // false on all replay/probe results
	AccountingEventID      string // stable original request ID, once, for settled
}

// Private and deliberately does NOT implement relaycommon.BillingSettler.
// A lane owner is never represented by an ordinary wallet session. Unsupported
// work must be rejected before allocation, not silently tried on another owner.
type paidLaneOwnerAdapter struct {
	port              paidLaneOwnerPort
	owner             paidLaneOwnerRef
	quote             paidLaneTextQuote
	dispatchAttempted bool
	observedIntent    *int // freeze before SQL; not durable recovery evidence
	mu                sync.Mutex
}

func newPaidLaneOwnerAdapter(port paidLaneOwnerPort, owner paidLaneOwnerRef, quote paidLaneTextQuote) (*paidLaneOwnerAdapter, error) {
	digest, err := quote.digest()
	if err != nil || port == nil || !owner.valid() || digest != owner.QuoteDigest {
		return nil, errPaidLaneAdapter
	}
	return &paidLaneOwnerAdapter{port: port, owner: owner, quote: quote}, nil
}

func (s *paidLaneOwnerAdapter) apply(ctx context.Context, action string, actual int) (paidLaneOwnerAck, error) {
	if ctx == nil || ctx.Err() != nil {
		return paidLaneOwnerAck{}, errPaidLaneAdapter
	}
	ack, err := s.port.apply(ctx, paidLaneOwnerEvent{Owner: s.owner, Action: action, Actual: actual})
	if err != nil {
		return paidLaneOwnerAck{}, err
	}
	// The port may have committed before cancellation was observed. Retain
	// that uncertainty on the original owner, but never hand a fresh dispatch
	// permission or a successful settlement acknowledgement to a cancelled
	// request. Recovery must explicitly confirm the same durable owner.
	if err := ctx.Err(); err != nil {
		return paidLaneOwnerAck{}, err
	}
	return validatePaidLaneOwnerAck(s.owner, action, ack)
}

func validatePaidLaneOwnerAck(owner paidLaneOwnerRef, action string, ack paidLaneOwnerAck) (paidLaneOwnerAck, error) {
	if ack.Owner != owner || ack.Actual < 0 || ack.Actual > common.MaxQuota ||
		(ack.FreshDispatchCommitted && (action != "dispatch" || ack.State != "lane_dispatched_v1")) {
		return paidLaneOwnerAck{}, errPaidLaneAdapter
	}
	switch ack.State {
	case "lane_held_v1", "lane_dispatched_v1", "lane_unknown_v1", "lane_refunded_v1":
		if ack.Actual != 0 || ack.AccountingEventID != "" {
			return paidLaneOwnerAck{}, errPaidLaneAdapter
		}
	case "lane_observed_v1":
		if ack.Actual > owner.Reserved || ack.AccountingEventID != "" {
			return paidLaneOwnerAck{}, errPaidLaneAdapter
		}
	case "lane_review_v1":
		if ack.AccountingEventID != "" {
			return paidLaneOwnerAck{}, errPaidLaneAdapter
		}
	case "lane_settled_v1":
		if ack.Actual > owner.Reserved || ack.AccountingEventID != owner.RequestID {
			return paidLaneOwnerAck{}, errPaidLaneAdapter
		}
	default:
		return paidLaneOwnerAck{}, errPaidLaneAdapter
	}
	return ack, nil
}

// Only a first acknowledged transition may permit one send. Mark attempted
// BEFORE calling the port. A timeout, replay, crash recovery, or cancelled
// client cannot create a second permission. A future transport wrapper must
// consume true exactly once using immutable outbound bytes; this is not wired.
func (s *paidLaneOwnerAdapter) dispatch(ctx context.Context, outbound []byte) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dispatchAttempted || s.observedIntent != nil || sha256.Sum256(outbound) != s.quote.OutboundDigest {
		return false, errPaidLaneAdapter
	}
	s.dispatchAttempted = true
	ack, err := s.apply(ctx, "dispatch", 0)
	if err != nil {
		return false, err
	}
	return ack.State == "lane_dispatched_v1" && ack.FreshDispatchCommitted, nil
}

func (s *paidLaneOwnerAdapter) retainUnknown(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ack, err := s.apply(ctx, "unknown", 0)
	if err == nil && ack.State != "lane_unknown_v1" {
		err = errPaidLaneAdapter
	}
	return err // never refunds or replays; stored owner remains authority
}

func (s *paidLaneOwnerAdapter) releaseNeverDispatched(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dispatchAttempted || s.observedIntent != nil {
		return errPaidLaneAdapter // local ambiguity is not non-delivery proof
	}
	ack, err := s.apply(ctx, "never_dispatched_refund", 0)
	if err == nil && ack.State != "lane_refunded_v1" {
		err = errPaidLaneAdapter
	}
	return err // capacity returns to ORIGINAL grant, not wallet/current Key
}

// Returns counterOwned=true even on any failure. Once selected, this owner
// forbids old async counters or SettleBilling's ordinary fallback. The port
// atomically owns used quota, request count and channel totals via its event.
func (s *paidLaneOwnerAdapter) observeAndSettle(ctx context.Context, c *gin.Context, info *relaycommon.RelayInfo, usage *dto.Usage) (counterOwned bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	actual, err := s.actualFromTerminal(c, info, usage)
	if err != nil {
		return true, err // no guessed usage, no money release
	}
	if s.observedIntent != nil && *s.observedIntent != actual {
		return true, errPaidLaneAdapter
	}
	s.observedIntent = &actual // failed intent write cannot allow refund or changed usage
	ack, err := s.apply(ctx, "observe", actual)
	if err != nil {
		return true, err
	}
	if ack.Actual != actual || ack.State == "lane_review_v1" {
		return true, errPaidLaneAdapter // includes actual above cap; no root top-up
	}
	if ack.State == "lane_settled_v1" {
		return true, nil
	}
	if ack.State != "lane_observed_v1" {
		return true, errPaidLaneAdapter
	}
	ack, err = s.apply(ctx, "settle", 0)
	if err == nil && (ack.State != "lane_settled_v1" || ack.Actual != actual) {
		err = errPaidLaneAdapter
	}
	return true, err
}

func (s *paidLaneOwnerAdapter) actualFromTerminal(c *gin.Context, info *relaycommon.RelayInfo, usage *dto.Usage) (int, error) {
	if c == nil || info == nil || info.IsStream || info.IsPlayground || info.TokenUnlimited ||
		info.RequestId != s.owner.RequestID || info.UserId != s.owner.UserID || info.TokenId != s.owner.TokenID ||
		model.BillingTokenFingerprint(info.TokenKey) != s.owner.TokenFingerprint || info.UsingGroup != s.quote.Group ||
		info.GetBillingModelName() != s.quote.Model || info.ChannelMeta == nil || info.ChannelId != s.quote.ChannelID ||
		info.ChannelType != constant.ChannelTypeOpenAI || info.RelayMode != relayconstant.RelayModeChatCompletions ||
		info.RelayFormat != types.RelayFormatOpenAI || info.GetFinalRequestRelayFormat() != types.RelayFormatOpenAI ||
		info.TieredBillingSnapshot != nil || !info.NativeBufferedOpenAIChatUsage ||
		!relaycommon.IsPlainNativeBufferedChatUsage(usage) || !canRecoverObservedTextSettlement(c, info, usage) {
		return 0, errPaidLaneAdapter
	}
	// Match the existing plain-text decimal policy, including its minimum-one
	// quota rounding, without consulting a mutable price/config/cached log.
	amount := decimal.NewFromInt(int64(usage.PromptTokens)).Add(decimal.NewFromInt(int64(usage.CompletionTokens)).
		Mul(decimal.NewFromFloat(s.quote.CompletionRatio))).Mul(decimal.NewFromFloat(s.quote.ModelRatio)).
		Mul(decimal.NewFromFloat(s.quote.GroupRatio))
	quota, clamp := common.QuotaFromDecimalChecked(amount)
	if clamp != nil || quota < 0 {
		return 0, errPaidLaneAdapter
	}
	if quota == 0 {
		quota = 1
	}
	return quota, nil
}

// Freeze the narrow price subset and exact final outbound-body digest. This
// does not prove an input bound or permission: the actual relay transport must
// use these bytes with no later plugin/override/retry mutation and serialize
// current authorization with the grant lock and supplied groupConfigVersion. The version is
// not rechecked against current settings during original-owner settlement.
// OutputLimit is not an input-cost proof: this path remains unqualified.
// This adapter is deliberately not registered.
func freezePaidLaneTextQuote(info *relaycommon.RelayInfo, outbound []byte, outputLimit int, groupConfigVersion int64) (paidLaneTextQuote, error) {
	if info == nil || info.IsStream || info.IsPlayground || info.TokenUnlimited || info.IsChannelTest || info.RetryIndex != 0 ||
		info.RelayMode != relayconstant.RelayModeChatCompletions || info.RelayFormat != types.RelayFormatOpenAI ||
		info.GetFinalRequestRelayFormat() != types.RelayFormatOpenAI || info.ChannelMeta == nil ||
		info.ChannelType != constant.ChannelTypeOpenAI || (info.BillingSource != "" && info.BillingSource != BillingSourceWallet) ||
		info.TieredBillingSnapshot != nil || info.PriceData.UsePrice || info.PriceData.FreeModel ||
		len(info.PriceData.OtherRatios()) != 0 || info.QuotaClamp != nil || info.VendorToolUsage != nil ||
		info.ResponsesUsageInfo != nil || info.GetOriginModelName() != info.GetBillingModelName() ||
		!paidLaneSupportedModel(info.GetBillingModelName()) || !paidLaneSupportedModel(info.GetUpstreamModelName()) ||
		validatePaidLaneOutbound(outbound, info.GetUpstreamModelName(), outputLimit) != nil {
		return paidLaneTextQuote{}, errPaidLaneAdapter
	}
	q := paidLaneTextQuote{Version: 1, GroupConfigVersion: groupConfigVersion, Model: info.GetBillingModelName(), Group: info.UsingGroup,
		ChannelID: info.ChannelId, ModelRatio: info.PriceData.ModelRatio, CompletionRatio: info.PriceData.CompletionRatio,
		GroupRatio: info.PriceData.GroupRatioInfo.GroupRatio, OutputLimit: outputLimit, OutboundDigest: sha256.Sum256(outbound)}
	_, err := q.digest()
	return q, err
}

// V1 has one durable model name for pricing and original Key authorization.
// A selected provider may use a different native wire name, but a virtual
// tariff alias may not replace the authorized requested model in that quote.
func paidLaneSupportedModel(name string) bool {
	return name != "" && strings.TrimSpace(name) == name && !strings.HasSuffix(name, "search-preview")
}

// Allowlist final native JSON, including message keys. Unknown/duplicate fields
// fail closed so a tools/modalities/service-tier/override addition cannot quietly
// change the sealed quote semantics. No raw text is persisted by this adapter.
func validatePaidLaneOutbound(body []byte, model string, cap int) error {
	fields, err := paidLaneJSONFields(body)
	if err != nil || model == "" || cap <= 0 {
		return errPaidLaneAdapter
	}
	for name := range fields {
		switch name {
		case "model", "messages", "max_tokens", "max_completion_tokens", "stream", "n", "temperature", "top_p":
		default:
			return errPaidLaneAdapter
		}
	}
	var sentModel string
	if json.Unmarshal(fields["model"], &sentModel) != nil || sentModel != model {
		return errPaidLaneAdapter
	}
	limit, old := fields["max_completion_tokens"]
	legacy, legacyPresent := fields["max_tokens"]
	if old == legacyPresent {
		return errPaidLaneAdapter
	}
	if legacyPresent {
		limit = legacy
	}
	var output uint64
	if json.Unmarshal(limit, &output) != nil || output != uint64(cap) {
		return errPaidLaneAdapter
	}
	if raw, ok := fields["stream"]; ok && string(raw) != "false" {
		return errPaidLaneAdapter
	}
	if raw, ok := fields["n"]; ok && string(raw) != "1" {
		return errPaidLaneAdapter
	}
	for _, name := range []string{"temperature", "top_p"} {
		if raw, ok := fields[name]; ok {
			var value float64
			maximum := 1.0
			if name == "temperature" {
				maximum = 2
			}
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &value) != nil || value < 0 || value > maximum {
				return errPaidLaneAdapter
			}
		}
	}
	var messages []json.RawMessage
	if json.Unmarshal(fields["messages"], &messages) != nil || len(messages) == 0 {
		return errPaidLaneAdapter
	}
	for _, raw := range messages {
		message, err := paidLaneJSONFields(raw)
		if err != nil || len(message) != 2 {
			return errPaidLaneAdapter
		}
		var role, content string
		if json.Unmarshal(message["role"], &role) != nil || json.Unmarshal(message["content"], &content) != nil ||
			bytes.Equal(bytes.TrimSpace(message["content"]), []byte("null")) {
			return errPaidLaneAdapter
		}
		switch role {
		case "system", "developer", "user", "assistant":
		default:
			return errPaidLaneAdapter
		}
	}
	return nil
}

func paidLaneJSONFields(raw []byte) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return nil, errPaidLaneAdapter
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		name, err := decoder.Token()
		key, ok := name.(string)
		if err != nil || !ok {
			return nil, errPaidLaneAdapter
		}
		if _, exists := fields[key]; exists {
			return nil, errPaidLaneAdapter
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			return nil, errPaidLaneAdapter
		}
		fields[key] = value
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim('}') {
		return nil, errPaidLaneAdapter
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errPaidLaneAdapter
	}
	return fields, nil
}
