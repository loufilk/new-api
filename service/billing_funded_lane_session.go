package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"net/http"
	"reflect"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/internal/fundedhttp"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

const fundedLaneSource = "lane_paid_v1"

type fundedLaneFunding struct{}

func (fundedLaneFunding) Source() string       { return fundedLaneSource }
func (fundedLaneFunding) PreConsume(int) error { return model.ErrFundedLaneV1Unavailable }
func (fundedLaneFunding) Settle(int) error     { return model.ErrFundedLaneV1Unavailable }
func (fundedLaneFunding) Refund() error        { return model.ErrFundedLaneV1Unavailable }

// The original native ingress/profile/quote and model owner stay private to the
// BillingSession. Neither a replayed HTTP header nor a replaced RelayInfo can
// manufacture a funded session or a second outbound attempt.
type fundedLaneSession struct {
	service       *fundedLaneService
	ingress       *billingAdmissionIngressPin
	provider      fundedLaneProvider
	quote         paidlanequote.Quote
	requestCtx    context.Context
	owner         model.PaidLaneV1OwnerRef
	receipt       model.PaidLaneV1Receipt
	clientIP      string
	reserveTried  bool
	dispatched    bool
	response      *fundedLaneCapture
	locks         *model.BillingRequestLockObservation
	reserveMS     float64
	dispatchMS    float64
	writeFenceMS  float64
	headersWaitMS float64
	observeMS     float64
	settleMS      float64
	traceWritten  bool
}

func fundedLaneError(c *gin.Context, stage string, err error) *types.NewAPIError {
	var ctx context.Context = context.Background()
	if c != nil {
		ctx = c
	}
	logger.LogError(ctx, "event=funded_lane_rejected stage="+stage+" cause="+common.MaskSensitiveLogInfo(err.Error()))
	if errors.Is(err, model.ErrFundedLaneV1Capacity) {
		return types.NewErrorWithStatusCode(err, "funded_lane_capacity", http.StatusTooManyRequests, types.ErrOptionWithSkipRetry())
	}
	return types.NewErrorWithStatusCode(errors.New("funded lane reservation is unavailable"), "funded_lane_unavailable", http.StatusServiceUnavailable, types.ErrOptionWithSkipRetry())
}

func newFundedLaneBillingSession(c *gin.Context, info *relaycommon.RelayInfo, pin *billingAdmissionIngressPin) (*BillingSession, *types.NewAPIError) {
	runtime := fundedLaneServing.Load()
	if runtime == nil || !runtime.users[info.UserId] || !FundedLaneUsesEscrow(c) || !validBillingAdmissionChannel(c, info, pin) ||
		info.TokenUnlimited || info.IsChannelTest || info.RetryIndex != 0 || info.TieredBillingSnapshot != nil ||
		info.PriceData.UsePrice || info.PriceData.FreeModel || len(info.PriceData.OtherRatios()) != 0 ||
		info.QuotaClamp != nil || info.VendorToolUsage != nil || info.ResponsesUsageInfo != nil {
		return nil, fundedLaneError(c, "session_policy", model.ErrFundedLaneV1Unavailable)
	}
	p, exists := runtime.providers[fundedLaneProviderKey(info.ChannelId, info.GetBillingModelName())]
	credential := sha256.Sum256([]byte(info.ApiKey))
	if !exists || p.qualification.Origin != billingAdmissionUpstreamOrigin(info) ||
		p.qualification.CredentialSHA256 != hex.EncodeToString(credential[:]) || p.qualification.Organization != info.Organization ||
		pin.facts.outputCap < 1 || pin.facts.outputCap > uint(p.qualification.MaxBilledOutput) {
		return nil, fundedLaneError(c, "provider_binding", model.ErrFundedLaneV1Unavailable)
	}
	version, ok := c.Get(model.GroupConfigVersionContextKey)
	groupVersion, typed := version.(int64)
	if !ok || !typed || groupVersion < 0 {
		return nil, fundedLaneError(c, "group_version", model.ErrFundedLaneV1Unavailable)
	}
	q := paidlanequote.Quote{Version: 2, Model: info.GetBillingModelName(), Group: info.UsingGroup,
		GroupConfigVersion: groupVersion, ChannelID: info.ChannelId, ModelRatio: info.PriceData.ModelRatio,
		CompletionRatio: info.PriceData.CompletionRatio, GroupRatio: info.PriceData.GroupRatioInfo.GroupRatio,
		OutputLimit: int(pin.facts.outputCap), InputLimit: p.qualification.MaxBilledInput, ProviderContractDigest: p.commitment}
	// OutboundDigest is set only by the final native sender. This prepared
	// budget is not a durable hold; no network call can occur before Reserve.
	held, err := fundedLaneMaximumCharge(q)
	if err != nil {
		return nil, fundedLaneError(c, "maximum_charge", err)
	}
	ctx, observation := model.WithBillingRequestLockObservation(c.Request.Context())
	c.Request = c.Request.WithContext(ctx)
	lane := &fundedLaneSession{service: runtime, ingress: pin, provider: p, quote: q,
		requestCtx: ctx, clientIP: c.ClientIP(), locks: observation}
	s := &BillingSession{relayInfo: info, funding: fundedLaneFunding{}, preConsumedQuota: held, fundedLane: lane}
	s.syncRelayInfo()
	return s, nil
}

func fundedLaneMaximumCharge(q paidlanequote.Quote) (int, error) {
	if q.InputLimit < 1 || q.OutputLimit < 1 || q.ModelRatio <= 0 || q.GroupRatio <= 0 || q.CompletionRatio < 0 {
		return 0, model.ErrFundedLaneV1Unavailable
	}
	for _, value := range [...]float64{q.ModelRatio, q.GroupRatio, q.CompletionRatio} {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return 0, model.ErrFundedLaneV1Unavailable
		}
	}
	amount := decimal.NewFromInt(int64(q.InputLimit)).Add(decimal.NewFromInt(int64(q.OutputLimit)).Mul(decimal.NewFromFloat(q.CompletionRatio))).
		Mul(decimal.NewFromFloat(q.ModelRatio)).Mul(decimal.NewFromFloat(q.GroupRatio)).Ceil()
	held, err := common.QuotaFromDecimalStrict(amount)
	if err != nil || held < 1 {
		return 0, model.ErrFundedLaneV1Unavailable
	}
	return held, nil
}

func IsFundedLaneSession(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	s, ok := info.Billing.(*BillingSession)
	return ok && s != nil && s.relayInfo == info && s.fundedLane != nil
}

// FundedLaneNativeRequestBody owns this explicitly qualified native protocol.
// It preserves the authenticated semantic request and asks the provider for
// terminal usage independently of ordinary conversion/pass-through settings.
// The final sender still revalidates these exact bytes before reserving money.
func FundedLaneNativeRequestBody(c *gin.Context, info *relaycommon.RelayInfo) ([]byte, *types.NewAPIError) {
	if !IsFundedLaneSession(info) {
		return nil, fundedLaneError(c, "native_body_session", model.ErrFundedLaneV1Unavailable)
	}
	s := info.Billing.(*BillingSession)
	s.mu.Lock()
	defer s.mu.Unlock()
	lane := s.fundedLane
	pin, apiErr := checkedBillingAdmissionIngress(c)
	if apiErr != nil || pin == nil || pin != lane.ingress || pin.original == nil ||
		!validBillingAdmissionChannel(c, info, pin) || !reflect.DeepEqual(info.Request, pin.original) ||
		lane.reserveTried || lane.dispatched || s.settled || s.refunded || s.taskOwned {
		return nil, fundedLaneError(c, "native_body_binding", model.ErrFundedLaneV1Unavailable)
	}
	wire := *pin.original
	wire.StreamOptions = nil
	if pin.facts.stream {
		wire.StreamOptions = &dto.StreamOptions{IncludeUsage: true}
	}
	body, err := common.Marshal(&wire)
	if err != nil {
		return nil, fundedLaneError(c, "native_body_encoding", err)
	}
	if len(body) == 0 || len(body) > MaxScopedTextIngressBytes {
		return nil, fundedLaneError(c, "native_body_size", model.ErrFundedLaneV1Unavailable)
	}
	return body, nil
}

func (s *BillingSession) reserveFundedLanePreparedLocked(target int) error {
	if s.fundedLane == nil || target < 0 || s.settled || s.refunded || s.taskOwned || s.fundedLane.dispatched ||
		s.fundedLane.reserveTried || target > common.MaxQuota {
		return model.ErrFundedLaneV1Unavailable
	}
	// The separately qualified whole-input ceiling owns this path's hold.
	// A local tokenizer/byte estimate does not replace that original contract.
	return nil
}

func (s *BillingSession) prepareFundedLaneOwnerLocked(ctx context.Context, body []byte) error {
	lane := s.fundedLane
	if lane.reserveTried || lane.dispatched || len(body) == 0 || len(body) > MaxScopedTextIngressBytes {
		return model.ErrFundedLaneV1Unavailable
	}
	q := lane.quote
	q.OutboundDigest = sha256.Sum256(body)
	wire, digest, err := paidlanequote.Canonical(q)
	if err != nil {
		return err
	}
	started := time.Now()
	defer func() { lane.reserveMS = float64(time.Since(started).Microseconds()) / 1000 }()
	grants, err := lane.service.grantHints(ctx, s.relayInfo.UserId, s.relayInfo.TokenId, lane.ingress.fingerprint)
	if err != nil {
		return err
	}
	if len(grants) == 0 {
		return model.ErrFundedLaneV1Capacity
	}
	// Hash only selects a shard; the SQL transaction checks the grant's current
	// balance, allocated caps, lease and authorization. A failure never selects
	// a second owner or retries an uncertain mutation on another shard.
	requestHash := sha256.Sum256([]byte(s.relayInfo.RequestId))
	selected := int(binary.LittleEndian.Uint64(requestHash[:8]) % uint64(len(grants)))
	g := grants[selected].Grant
	lane.quote = q
	lane.owner = model.PaidLaneV1OwnerRef{RequestID: s.relayInfo.RequestId, LaneID: g.LaneID, Epoch: g.Epoch,
		Generation: g.Generation, UserID: g.UserID, TokenID: g.TokenID, TokenFingerprint: g.TokenFingerprint,
		TokenRevision: g.TokenRevision, UserAuthVersion: g.UserAuthVersion, UserRevision: g.UserRevision,
		QuoteDigest: digest, Reserved: s.preConsumedQuota}
	lane.reserveTried = true
	if g.UserID != s.relayInfo.UserId || g.TokenID != s.relayInfo.TokenId || g.TokenFingerprint != lane.ingress.fingerprint {
		return model.ErrFundedLaneV1Unavailable
	}
	receipt, err := lane.service.runtime.Reserve(ctx, lane.owner, wire, lane.clientIP)
	if err != nil {
		return err
	}
	if !receipt.Committed || receipt.Replayed || receipt.Owner != lane.owner || receipt.State != "lane_held_v1" || !bytes.Equal(receipt.Quote, wire) {
		return model.ErrFundedLaneV1Unavailable
	}
	lane.receipt = receipt
	return nil
}

// SendFundedLaneHTTPAttempt is called by the owned native HTTP sender. Its
// callback must use the owned native client and the immutable body exactly once.
// Its real connection write receipt ends the authorization transaction before
// waiting for headers. Body reads remain bound to the original request context.
func SendFundedLaneHTTPAttempt(c *gin.Context, info *relaycommon.RelayInfo, body []byte, target string,
	send func(context.Context, []byte) (*http.Response, error)) (*http.Response, error) {
	if !IsFundedLaneSession(info) || send == nil {
		return nil, fundedLaneError(c, "session_identity", model.ErrFundedLaneV1Unavailable)
	}
	s := info.Billing.(*BillingSession)
	s.mu.Lock()
	defer s.mu.Unlock()
	lane := s.fundedLane
	pin, apiErr := checkedBillingAdmissionIngress(c)
	if apiErr != nil || pin == nil || pin != lane.ingress || !validBillingAdmissionChannel(c, info, pin) ||
		target != lane.provider.qualification.Origin+"/v1/chat/completions" || lane.dispatched || lane.reserveTried ||
		s.settled || s.refunded || s.taskOwned || info.OutputReservation == nil || info.OutputReservation.Status != "reserved" {
		return nil, fundedLaneError(c, "send_binding", model.ErrFundedLaneV1Unavailable)
	}
	wire, facts, err := decodeScopedChatBodyDTO(body)
	if err != nil || facts != pin.facts || facts.stream && (wire.StreamOptions == nil || !wire.StreamOptions.IncludeUsage) {
		return nil, fundedLaneError(c, "final_native_body", model.ErrFundedLaneV1Unavailable)
	}
	original := *pin.original
	wire.StreamOptions, original.StreamOptions = nil, nil
	if !reflect.DeepEqual(wire, &original) {
		return nil, fundedLaneError(c, "original_dto", model.ErrFundedLaneV1Unavailable)
	}
	credential := sha256.Sum256([]byte(info.ApiKey))
	if hex.EncodeToString(credential[:]) != lane.provider.qualification.CredentialSHA256 ||
		info.Organization != lane.provider.qualification.Organization {
		return nil, fundedLaneError(c, "credential_binding", model.ErrFundedLaneV1Unavailable)
	}
	if err := s.prepareFundedLaneOwnerLocked(lane.requestCtx, body); err != nil {
		return nil, fundedLaneError(c, "reserve", err)
	}
	started := time.Now()
	defer func() { lane.dispatchMS = float64(time.Since(started).Microseconds()) / 1000 }()
	receipt, attempt, err := lane.service.runtime.PrepareFencedDispatch(lane.requestCtx, lane.owner, lane.quote.OutboundDigest, lane.clientIP)
	// A missing acknowledgement can still leave DISPATCHED. This in-process
	// session cannot create another attempt and cancellation must consult PG.
	lane.dispatched = true
	if err != nil || attempt == nil || !receipt.Committed {
		return nil, fundedLaneError(c, "dispatch", model.ErrFundedLaneV1Unavailable)
	}
	lane.receipt = receipt
	var response *http.Response
	var writeFenceNanos atomic.Int64
	err = attempt.SendUntilWritten(lane.requestCtx, body, func(callCtx context.Context, frozen []byte, written func(error) error) error {
		wireCtx, receiptErr := fundedhttp.WithWriteReceipt(callCtx, frozen, func(writeErr error) error {
			ackErr := written(writeErr)
			if writeErr == nil && ackErr == nil {
				writeFenceNanos.Store(time.Since(started).Nanoseconds())
			}
			return ackErr
		})
		if receiptErr != nil {
			return receiptErr
		}
		common.SetContextKey(c, constant.ContextKeyUpstreamRequestUnsent, false)
		common.SetContextKey(c, constant.ContextKeyUpstreamRequestAttempted, true)
		var sendErr error
		response, sendErr = send(wireCtx, frozen)
		return sendErr
	})
	if fence := time.Duration(writeFenceNanos.Load()); fence > 0 {
		lane.writeFenceMS = float64(fence.Microseconds()) / 1000
		lane.headersWaitMS = float64(max(time.Duration(0), time.Since(started)-fence).Microseconds()) / 1000
	}
	if err != nil {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		return nil, fundedLaneError(c, "send", err)
	}
	if response == nil || response.Body == nil {
		return nil, fundedLaneError(c, "response", model.ErrFundedLaneV1Unavailable)
	}
	lane.response = newFundedLaneCapture(response, lane.quote, info.IsStream)
	response.Body = lane.response
	return response, nil
}

func (s *BillingSession) settleFundedLaneLocked(expected int) error {
	lane := s.fundedLane
	if lane == nil || !lane.dispatched || lane.response == nil || s.refunded || s.taskOwned {
		return model.ErrFundedLaneV1Unavailable
	}
	proof, err := lane.response.proof()
	if err != nil {
		lane.emitTrace("unresolved")
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(lane.requestCtx), 5*time.Second)
	defer cancel()
	started := time.Now()
	observed, echo, err := lane.service.runtime.Observe(ctx, lane.owner, proof)
	lane.observeMS = float64(time.Since(started).Microseconds()) / 1000
	if err != nil || !observed.Committed || echo != proof || observed.State == "lane_review_v1" {
		lane.emitTrace("review")
		return model.ErrFundedLaneV1Unavailable
	}
	lane.receipt = observed
	// Native evidence and the original quote own the charge. A disagreement
	// with downstream pricing cannot hydrate a misleading successful receipt.
	if observed.Actual != expected {
		lane.emitTrace("pricing_mismatch")
		return errors.New("funded lane observed charge differs from downstream pricing")
	}
	started = time.Now()
	settled, err := lane.service.runtime.Settle(ctx, lane.owner)
	lane.settleMS = float64(time.Since(started).Microseconds()) / 1000
	if err != nil || !settled.Committed || settled.State != "lane_settled_v1" || settled.Owner != lane.owner || settled.Actual != expected {
		lane.emitTrace("settlement_pending")
		return model.ErrFundedLaneV1Unavailable
	}
	lane.receipt = settled
	s.settled, s.fundingSettled, s.actualSettled = true, true, settled.Actual
	lane.emitTrace("settled")
	return nil
}

func (s *BillingSession) refundFundedLaneLocked() {
	lane := s.fundedLane
	if lane == nil || s.settled || s.refunded {
		return
	}
	if !lane.reserveTried {
		s.refunded = true
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(lane.requestCtx), 5*time.Second)
	defer cancel()
	// This operation verifies original held owner and durable absence of a
	// dispatch marker. An HTTP error, lost acknowledgement or lease expiry does
	// not confer cancellation authority. Unknown/dispatched money stays held.
	receipt, err := lane.service.runtime.CancelBeforeDispatch(ctx, lane.owner)
	if err == nil && receipt.Committed {
		s.refunded = true
		lane.emitTrace("cancelled")
		return
	}
	lane.emitTrace("unresolved")
}

func (s *BillingSession) preserveFundedLaneLocked() {
	lane := s.fundedLane
	s.taskOwned = true
	if lane.response != nil {
		if proof, err := lane.response.proof(); err == nil {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(lane.requestCtx), 5*time.Second)
			defer cancel()
			started := time.Now()
			receipt, _, observeErr := lane.service.runtime.Observe(ctx, lane.owner, proof)
			lane.observeMS = float64(time.Since(started).Microseconds()) / 1000
			if observeErr == nil && receipt.Committed {
				lane.receipt = receipt
			}
		}
	}
	lane.emitTrace("unresolved")
}

func (lane *fundedLaneSession) emitTrace(state string) {
	if lane == nil || !lane.service.trace || lane.traceWritten || lane.owner.RequestID == "" {
		return
	}
	lane.traceWritten = true
	wallet, token := lane.locks.Counts()
	report := map[string]any{"schema": "funded-lanes-trace-v1", "request_id": lane.owner.RequestID,
		"phase": "terminal", "source": fundedLaneSource, "state": state, "lane_id": lane.owner.LaneID,
		"funding_epoch": lane.owner.Epoch, "holder_generation": lane.owner.Generation,
		"user_id": lane.owner.UserID, "token_id": lane.owner.TokenID, "root_wallet_lock_count": wallet,
		"root_token_lock_count": token, "reserve_ms": lane.reserveMS, "dispatch_ms": lane.dispatchMS,
		"write_fence_ms": lane.writeFenceMS, "headers_wait_ms": lane.headersWaitMS,
		"observe_ms": lane.observeMS, "settle_ms": lane.settleMS, "settlement_queue_ms": 0,
		"batch_size": 1, "batch_id": lane.owner.RequestID}
	if wire, err := common.Marshal(report); err == nil {
		common.SysLog("funded_lane_trace " + string(wire))
	}
}
