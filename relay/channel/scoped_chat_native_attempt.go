package channel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/service"
)

const (
	scopedChatNativeResponseLimit = 8 << 20
	scopedChatNativeAttemptLimit  = 10 * time.Minute
)

var errScopedChatNativeAttempt = errors.New("scoped Chat native attempt unavailable")

// A private composition seam, not an authority factory or configuration flag.
// A real invocation must consume its own fresh committed exact-bound permit.
// Synthetic acknowledgements exist only in test composition; no runtime caller.
type scopedChatNativeAuthorize func(context.Context, scopedChatNativeDispatchBinding) error

type scopedChatNativeDispatchBinding struct {
	method, target string
	body           [sha256.Size]byte
}

type scopedChatNativeAttempt struct{ state *scopedChatNativeAttemptState }
type scopedChatNativeAttemptState struct {
	taken    atomic.Bool
	source   *scopedChatNativeWireSource
	receipt  *scopedChatNativeWireReceipt
	expected scopedChatNativeWireExpectation
	binding  scopedChatNativeDispatchBinding
}

type scopedChatNativePinnedTarget struct {
	endpoint url.URL
	roots    *x509.CertPool
}

func (p scopedChatNativePinnedTarget) scopedChatNativeTarget() (url.URL, *x509.CertPool) {
	return p.endpoint, p.roots
}

func newScopedChatNativeAttempt(source *scopedChatNativeWireSource, receipt *scopedChatNativeWireReceipt) (*scopedChatNativeAttempt, error) {
	return newScopedChatNativeAttemptMode(source, receipt, false)
}

func newScopedChatNativeStreamAttempt(source *scopedChatNativeWireSource, receipt *scopedChatNativeWireReceipt) (*scopedChatNativeAttempt, error) {
	return newScopedChatNativeAttemptMode(source, receipt, true)
}

func newScopedChatNativeAttemptMode(source *scopedChatNativeWireSource, receipt *scopedChatNativeWireReceipt, stream bool) (*scopedChatNativeAttempt, error) {
	if receipt == nil || receipt.issuer != source || receipt.expected.stream != stream || receipt.digest != sha256.Sum256(receipt.decoded) || !validScopedChatNativeWireBody(receipt.decoded, receipt.expected) {
		return nil, errScopedChatNativeAttempt
	}
	if stream {
		var body struct {
			StreamOptions *struct {
				IncludeUsage bool `json:"include_usage"`
			} `json:"stream_options"`
		}
		if json.Unmarshal(receipt.decoded, &body) != nil || body.StreamOptions == nil || !body.StreamOptions.IncludeUsage {
			return nil, errScopedChatNativeAttempt
		}
	}
	target, roots, err := source.target()
	if err != nil || receipt.target != target.String() {
		return nil, errScopedChatNativeAttempt
	}
	if roots != nil {
		roots = roots.Clone()
	}
	pinned := &scopedChatNativeWireSource{policy: scopedChatNativePinnedTarget{target, roots}}
	owned, err := pinned.prepareWire(bytes.Clone(receipt.decoded), receipt.expected)
	if err != nil {
		return nil, errScopedChatNativeAttempt
	}
	return &scopedChatNativeAttempt{state: &scopedChatNativeAttemptState{
		source: pinned, receipt: owned, expected: owned.expected,
		binding: scopedChatNativeDispatchBinding{http.MethodPost, target.String(), owned.digest},
	}}, nil
}

// Local transport facts only. Entered does not prove execution; even a failed
// dial remains unknown. Complete HTTP does not prove usage, settlement or refund.
// ClaimAcknowledged may be true when cancellation prevented entering Do.
type scopedChatNativeAttemptResult struct {
	ClaimAcknowledged, Entered, Completed bool
	Status                                int
	response                              *scopedChatNativeResponse
	stream                                *scopedChatNativeReceivedStream
}

// The inspector's scalar evidence is not a received-stream observation. This
// envelope is minted only from the owned HTTP response and pins the exact
// attempt/context; the concrete permit entrypoint additionally pins its permit.
// Synthetic test-authorized receives retain a nil permit and cannot be mistaken
// for a real invocation. No cross-package observation adapter exists yet.
type scopedChatNativeReceivedStream struct {
	state *scopedChatNativeReceivedStreamState
}

type scopedChatNativeReceivedStreamState struct {
	evidence scopedChatNativeSSEEvidence
	attempt  *scopedChatNativeAttemptState
	context  context.Context
	permit   *service.ScopedChatDispatchPermit
}

func (scopedChatNativeReceivedStream) String() string {
	return "[scoped Chat stream terminal candidate]"
}
func (r scopedChatNativeReceivedStream) GoString() string { return r.String() }
func (r scopedChatNativeReceivedStream) Format(state fmt.State, _ rune) {
	_, _ = state.Write([]byte(r.String()))
}

type scopedChatNativeResponse struct {
	body   []byte
	digest [sha256.Size]byte
}

// No exported issuer, target, credential, client injection or public route.
func scopedChatNativePermitAuthorizer(permit *service.ScopedChatDispatchPermit) scopedChatNativeAuthorize {
	if permit == nil {
		return nil
	}
	return func(ctx context.Context, binding scopedChatNativeDispatchBinding) error {
		return permit.Consume(ctx, service.ScopedChatDispatchBinding{
			OutboundDigest: binding.body,
			TargetDigest:   sha256.Sum256([]byte(binding.method + "\n" + binding.target)),
		})
	}
}

func (a *scopedChatNativeAttempt) sendWithPermit(ctx context.Context, permit *service.ScopedChatDispatchPermit) (scopedChatNativeAttemptResult, error) {
	return a.send(ctx, scopedChatNativePermitAuthorizer(permit))
}

// Only the transport consumes the frozen request and committed exact permit.
// No production route or credential issuer calls this. It emits validated
// nonterminal frames only. Finish/usage/DONE are held for the future original-ledger
// observation/settlement adapter; this function never calls that adapter itself.
func (a *scopedChatNativeAttempt) sendStreamWithPermit(ctx context.Context, permit *service.ScopedChatDispatchPermit, sink scopedChatNativeSSEFrameSink) (scopedChatNativeAttemptResult, error) {
	result, err := a.sendStream(ctx, scopedChatNativePermitAuthorizer(permit), sink)
	if err == nil && result.Completed && result.stream != nil && result.stream.state != nil && result.stream.state.attempt == a.state {
		result.stream.state.permit = permit
	}
	return result, err
}

func (a *scopedChatNativeAttempt) sendStream(ctx context.Context, authorize scopedChatNativeAuthorize, sink scopedChatNativeSSEFrameSink) (scopedChatNativeAttemptResult, error) {
	if sink == nil {
		return scopedChatNativeAttemptResult{}, errScopedChatNativeAttempt
	}
	return a.sendMode(ctx, authorize, sink)
}

func (a *scopedChatNativeAttempt) send(ctx context.Context, authorize scopedChatNativeAuthorize) (scopedChatNativeAttemptResult, error) {
	return a.sendMode(ctx, authorize, nil)
}

func (a *scopedChatNativeAttempt) sendMode(ctx context.Context, authorize scopedChatNativeAuthorize, sink scopedChatNativeSSEFrameSink) (result scopedChatNativeAttemptResult, retErr error) {
	if a == nil || a.state == nil || !a.state.taken.CompareAndSwap(false, true) || ctx == nil || ctx.Err() != nil || authorize == nil || a.state.expected.stream != (sink != nil) {
		return result, errScopedChatNativeAttempt
	}
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > scopedChatNativeAttemptLimit {
		return result, errScopedChatNativeAttempt
	}
	s := a.state
	req, err := s.source.renderRequest(ctx, s.receipt, s.expected)
	if err != nil {
		return result, errScopedChatNativeAttempt
	}
	if req.GetBody != nil || req.Method != s.binding.method || req.URL.String() != s.binding.target || sha256.Sum256(s.receipt.decoded) != s.binding.body {
		_ = req.Body.Close()
		return result, errScopedChatNativeAttempt
	}
	// A new, private HTTP/1 transport has no reused connection to retry. No
	// GetBody, idempotency header, proxy, redirect or retry loop exists.
	client, err := s.source.newDirectClient()
	if err != nil {
		_ = req.Body.Close()
		return result, errScopedChatNativeAttempt
	}
	transport := client.Transport.(*http.Transport)
	transport.DisableKeepAlives = true
	transport.DisableCompression = true
	transport.MaxResponseHeaderBytes = 64 << 10
	transport.ResponseHeaderTimeout = time.Until(deadline)
	client.Timeout = time.Until(deadline)
	defer transport.CloseIdleConnections()
	if err = authorize(ctx, s.binding); err != nil {
		_ = req.Body.Close()
		return result, errScopedChatNativeAttempt
	}
	result.ClaimAcknowledged = true
	if ctx.Err() != nil {
		_ = req.Body.Close()
		return result, errScopedChatNativeAttempt
	}
	result.Entered = true
	resp, err := client.Do(req)
	if err != nil || resp == nil || resp.Body == nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return result, errScopedChatNativeAttempt
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil || ctx.Err() != nil {
			result.Completed, result.response, result.stream = false, nil, nil
			retErr = errScopedChatNativeAttempt
		}
	}()
	result.Status = resp.StatusCode
	mediaType, _, mediaErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	expectedMedia := "application/json"
	if s.expected.stream {
		expectedMedia = "text/event-stream"
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || len(resp.Header.Values("Content-Type")) != 1 || mediaErr != nil || mediaType != expectedMedia || scopedChatNativeHasContentEncoding(resp.Header) || resp.ContentLength > scopedChatNativeResponseLimit || len(resp.Trailer) != 0 {
		return result, errScopedChatNativeAttempt
	}
	if s.expected.stream {
		if resp.StatusCode != http.StatusOK {
			return result, errScopedChatNativeAttempt
		}
		evidence, streamErr := readScopedChatNativeSSE(ctx, resp.Body, s.expected, sink)
		if streamErr != nil || ctx.Err() != nil || len(resp.Trailer) != 0 {
			return result, errScopedChatNativeAttempt
		}
		result.Completed, result.stream = true, &scopedChatNativeReceivedStream{state: &scopedChatNativeReceivedStreamState{evidence: *evidence, attempt: s, context: ctx}}
		return result, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, scopedChatNativeResponseLimit+1))
	if err != nil || ctx.Err() != nil || len(body) == 0 || len(body) > scopedChatNativeResponseLimit || len(resp.Trailer) != 0 {
		return result, errScopedChatNativeAttempt
	}
	result.Completed = true
	result.response = &scopedChatNativeResponse{body: body, digest: sha256.Sum256(body)}
	return result, nil
}

// This transport accepts only responses with no Content-Encoding field at all.
// Header.Get cannot distinguish absence from a present empty field, and does
// not express the requirement on the entire field list.
func scopedChatNativeHasContentEncoding(header http.Header) bool {
	for name := range header {
		if strings.EqualFold(name, "Content-Encoding") {
			return true
		}
	}
	return false
}
