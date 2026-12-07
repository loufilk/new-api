package model

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanebound"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/QuantumNous/new-api/internal/paidlanestream"
	"gorm.io/gorm"
)

// This constructor is deliberately private and loopback-only. The production
// factory/credential integration remains sealed. It cannot select a provider,
// follow a redirect, use an environment proxy or accept a caller's transport.
// A live provider factory additionally needs its own input-bound and retired
// writer/egress contracts; the isolated endpoint supplies those test facts.
type paidLaneV1LoopbackSSETransport struct {
	endpoint  string
	channelID int
	client    *http.Client
}

// The synthetic loopback provider has one explicit pricing contract: two
// billed input tokens including framing, the requested billed output cap and
// no other fees. This is not an estimator or a real-provider implementation.
// The fixture server and its negative cases exercise this exact contract.
func (t *paidLaneV1LoopbackSSETransport) checkHold(ref PaidLaneV1OwnerRef, quote paidlanequote.Quote, raw []byte) error {
	if t == nil || t.client == nil || quote.ChannelID != t.channelID {
		return paidlanebound.ErrUnproven
	}
	owner, err := common.Marshal(ref.binding())
	if err != nil {
		return err
	}
	route, err := common.Marshal(struct {
		Endpoint string
		Channel  int
	}{t.endpoint, t.channelID})
	if err != nil {
		return err
	}
	scope := paidlanebound.Scope{RequestID: ref.RequestID, OwnerCommitment: sha256.Sum256(owner),
		RouteAccountCommitment: sha256.Sum256(route), BillingPolicyCommitment: sha256.Sum256([]byte("isolated-loopback-two-input-plain-sse-v1"))}
	return paidlanebound.CheckHold(ref.Reserved, scope, quote, raw, func(target paidlanebound.Target) (paidlanebound.Coverage, error) {
		return paidlanebound.Coverage{Target: target, MaxBilledInputTokens: 2, PlainNativeOpenAIText: true,
			CoversAllBilledInput: true, EnforcedBilledOutputCap: true, OnlyFrozenTextRatioFees: true}, nil
	})
}

func newPaidLaneV1LoopbackSSETransport(cap billingLaneV1LabCapability, endpoint string, channelID int) (*paidLaneV1LoopbackSSETransport, error) {
	if !cap.isolatedFixture || channelID <= 0 {
		return nil, errBillingLaneV1Sealed
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" ||
		u.Path != "/v1/chat/completions" || !net.ParseIP(u.Hostname()).IsLoopback() {
		return nil, errBillingLaneV1Sealed
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return nil, errBillingLaneV1Sealed
	}
	transport := &http.Transport{
		Proxy: nil, DisableKeepAlives: true, DisableCompression: true,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		ResponseHeaderTimeout: 30 * time.Second, MaxResponseHeaderBytes: 64 << 10,
	}
	return &paidLaneV1LoopbackSSETransport{endpoint: u.String(), channelID: channelID,
		client: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}}, nil
}

// The only body reader owns the exact response returned by native Do. A copy
// shares both consumption and close state; no response, usage or sender callback
// can be injected by an outside caller. Header ACK is not usage evidence.
type paidLaneV1SSECustody struct{ state *paidLaneV1SSECustodyState }

type paidLaneV1SSECustodyState struct {
	consume      atomic.Bool
	close        sync.Once
	body         io.ReadCloser
	bodyCtx      context.Context
	cancel       context.CancelFunc
	stopOriginal func() bool
	store        *PaidLaneV1Store
	owner        PaidLaneV1OwnerRef
	outbound     [sha256.Size]byte
	model        string
}

func (c *paidLaneV1SSECustody) Close() {
	if c == nil || c.state == nil {
		return
	}
	s := c.state
	s.close.Do(func() {
		s.stopOriginal()
		s.cancel()
		_ = s.body.Close()
	})
}

// startNativeSSE keeps the original namespace/User/Key/control/owner/grant
// locks through one actual native Do and the fence transaction's COMMIT ACK.
// After that point only this response body may continue. Stop may commit while
// the body is in flight, but the original dispatched owner still prevents used
// closure, capacity release and reuse of the same lane epoch.
//
// Header/DB deadlines and body lifetime are distinct. The HTTP request uses
// the original caller lifecycle (bounded to 180 seconds), never the short DB
// context. Until COMMIT ACK, a short-deadline callback cancels that transport;
// it is successfully stopped before custody is handed out. A request already
// sent may finish after its old lease or Key expiry, but cannot mint a new send.
func (a *PaidLaneV1DispatchAttempt) startNativeSSE(ctx context.Context, body []byte, transport *paidLaneV1LoopbackSSETransport) (_ *paidLaneV1SSECustody, err error) {
	if a == nil || a.state == nil || !a.state.used.CompareAndSwap(false, true) || ctx == nil || ctx.Err() != nil ||
		transport == nil || transport.client == nil {
		return nil, errBillingLaneV1Owner
	}
	s := a.state
	frozen := bytes.Clone(body)
	if s.originalCtx == nil || s.originalCtx.Err() != nil || sha256.Sum256(frozen) != s.outbound {
		return nil, errBillingLaneV1Owner
	}
	requestShape, err := paidlanestream.DecodeRequest(frozen)
	if err != nil {
		return nil, err
	}
	if err = s.store.validate(ctx, s.owner); err != nil {
		return nil, err
	}
	bodyCtx, cancelBody := context.WithTimeout(ctx, 180*time.Second)
	stopOriginal := context.AfterFunc(s.originalCtx, cancelBody)
	ackCtx, cancelACK := context.WithTimeout(bodyCtx, 30*time.Second)
	stopACKTransport := context.AfterFunc(ackCtx, cancelBody)
	defer cancelACK()
	var response *http.Response
	handedOff := false
	defer func() {
		stopACKTransport()
		if !handedOff {
			stopOriginal()
			cancelBody()
			if response != nil && response.Body != nil {
				_ = response.Body.Close()
			}
		}
	}()
	var authorityCtx context.Context
	var cancelAuthority context.CancelFunc
	var stopAuthorityTransport func() bool
	defer func() {
		if stopAuthorityTransport != nil {
			stopAuthorityTransport()
		}
		if cancelAuthority != nil {
			cancelAuthority()
		}
	}()
	err = s.store.db.Session(&gorm.Session{NewDB: true, Context: ackCtx}).Transaction(func(tx *gorm.DB) error {
		quote, remaining, err := s.lockDispatchAuthorityTx(tx)
		if err != nil {
			return err
		}
		if quote.ChannelID != transport.channelID || quote.Model != requestShape.Model || quote.OutputLimit != requestShape.OutputLimit {
			return errBillingLaneV1Owner
		}
		if err := transport.checkHold(s.owner, quote, frozen); err != nil {
			return err
		}
		authorityCtx, cancelAuthority = context.WithTimeout(ackCtx, remaining)
		stopAuthorityTransport = context.AfterFunc(authorityCtx, cancelBody)
		if authorityCtx.Err() != nil || bodyCtx.Err() != nil || s.originalCtx.Err() != nil {
			return errBillingLaneV1Owner
		}
		req, err := http.NewRequestWithContext(bodyCtx, http.MethodPost, transport.endpoint, bytes.NewReader(frozen))
		if err != nil {
			return err
		}
		req.GetBody = nil // no automatic replay of this paid request's body
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		response, err = transport.client.Do(req)
		if err != nil {
			return err
		}
		mediaType, _, mediaErr := mime.ParseMediaType(response.Header.Get("Content-Type"))
		if response.Request != req || response.Body == nil || response.StatusCode != http.StatusOK || mediaErr != nil ||
			mediaType != "text/event-stream" || response.Header.Get("Content-Encoding") != "" ||
			authorityCtx.Err() != nil || bodyCtx.Err() != nil || s.originalCtx.Err() != nil {
			return errBillingLaneV1Owner
		}
		// No body is read here. The transaction must still reach PostgreSQL and
		// receive its own COMMIT ACK; a successful HTTP header alone cannot do it.
		var alive int
		return tx.Session(&gorm.Session{NewDB: true}).Raw("SELECT 1").Scan(&alive).Error
	})
	if err != nil {
		return nil, err
	}
	// false means cancellation has started or completed. Do not race it by
	// handing out a body that the short transaction timer may still close.
	if stopAuthorityTransport == nil || !stopAuthorityTransport() || !stopACKTransport() ||
		authorityCtx.Err() != nil || ackCtx.Err() != nil || bodyCtx.Err() != nil || s.originalCtx.Err() != nil {
		return nil, errBillingLaneV1Owner
	}
	handedOff = true
	return &paidLaneV1SSECustody{state: &paidLaneV1SSECustodyState{body: response.Body, bodyCtx: bodyCtx,
		cancel: cancelBody, stopOriginal: stopOriginal, store: s.store, owner: s.owner, outbound: s.outbound, model: requestShape.Model}}, nil
}

// Observe consumes and closes this one original body. Only a complete, strict
// raw SSE terminal can create the private SSE kind. Observation is durable
// before any settlement; unknown COMMIT returns no receipt and leaves recovery
// to the original request ID, without resending or reconstructing the response.
func (c *paidLaneV1SSECustody) Observe(ctx context.Context) (PaidLaneV1Receipt, error) {
	if c == nil || c.state == nil || !c.state.consume.CompareAndSwap(false, true) {
		return PaidLaneV1Receipt{}, errBillingLaneV1Owner
	}
	defer c.Close()
	if ctx == nil || ctx.Err() != nil {
		return PaidLaneV1Receipt{}, errBillingLaneV1Owner
	}
	s := c.state
	stopReader := context.AfterFunc(ctx, s.cancel)
	defer stopReader()
	if s.bodyCtx.Err() != nil {
		return PaidLaneV1Receipt{}, errBillingLaneV1Owner
	}
	e, err := paidlanestream.Read(s.body, s.model)
	if err != nil {
		return PaidLaneV1Receipt{}, err
	}
	if ctx.Err() != nil || s.bodyCtx.Err() != nil {
		return PaidLaneV1Receipt{}, errBillingLaneV1Owner
	}
	proof := billingLaneV1TerminalUsageProof{OutboundDigest: s.outbound, TerminalResponseDigest: e.ResponseDigest,
		PromptTokens: e.PromptTokens, CompletionTokens: e.CompletionTokens, TotalTokens: e.TotalTokens}
	if err = s.store.validate(ctx, s.owner); err != nil {
		return PaidLaneV1Receipt{}, err
	}
	var receipt PaidLaneV1Receipt
	err = s.store.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		var err error
		receipt, err = observeBillingLaneV1TerminalUsageKindTx(tx, s.store.cap, s.owner, proof, billingLaneV1SSEUsage)
		return err
	})
	if err != nil {
		return PaidLaneV1Receipt{}, err
	}
	if ctx.Err() != nil || s.bodyCtx.Err() != nil {
		return PaidLaneV1Receipt{}, errBillingLaneV1Owner
	}
	receipt.Committed = true
	return receipt, nil
}
