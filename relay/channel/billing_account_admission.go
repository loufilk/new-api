package channel

import (
	"bytes"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/internal/fundedhttp"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// Own the transport rather than cloning a configured/proxy RoundTripper. Every
// origin is supplied by the immutable startup allowlist; TLS verifies normally.
// Literal loopback HTTP uses this identical sender for owned local services.
var billingAdmissionNativeClient = sync.OnceValue(func() *http.Client {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Client{Transport: &http.Transport{
		DialContext: dialer.DialContext, Protocols: protocols,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, TLSHandshakeTimeout: 10 * time.Second,
		ResponseHeaderTimeout: 120 * time.Second, MaxIdleConns: 128, MaxIdleConnsPerHost: 128, IdleConnTimeout: 90 * time.Second,
	}, CheckRedirect: keepUpstreamRedirectResponse}
})

// Freeze the actual Body before final pricing inspection; GetBody is not
// accepted as proof of what an arbitrary reader will send. The native request
// is rendered from those owned bytes and retains only the built-in credential.
func prepareBillingAdmissionNativeHTTP(c *gin.Context, req *http.Request, info *relaycommon.RelayInfo) (*http.Request, *http.Client, []byte, *types.NewAPIError) {
	selected, apiErr := service.BillingAccountAdmissionRequestPluginGate(c, info.RelayFormat)
	if apiErr != nil || !selected {
		return req, nil, nil, apiErr
	}
	refuse := func() (*http.Request, *http.Client, []byte, *types.NewAPIError) {
		return nil, nil, nil, types.NewErrorWithStatusCode(model.ErrBillingAccountAdmissionUnavailable,
			"billing_account_admission_unavailable", http.StatusServiceUnavailable, types.ErrOptionWithSkipRetry())
	}
	origin := info.ChannelBaseUrl
	if origin == "" {
		origin = "https://api.openai.com"
	}
	if req == nil || req.URL == nil || !model.BillingAccountAdmissionUpstreamAllowed(req.URL.String()) ||
		req.URL.String() != origin+"/v1/chat/completions" || req.Method != http.MethodPost ||
		req.Host != "" && req.Host != req.URL.Host || req.Body == nil || info.OutputReservation == nil ||
		info.ApiKey == "" || req.Header.Get("Authorization") != "Bearer "+info.ApiKey ||
		req.Header.Get("OpenAI-Organization") != info.Organization {
		return refuse()
	}
	data, err := io.ReadAll(io.LimitReader(req.Body, service.MaxScopedTextIngressBytes+1))
	_ = req.Body.Close()
	if err != nil || len(data) > service.MaxScopedTextIngressBytes {
		return refuse()
	}
	expected := scopedChatNativeWireExpectation{model: info.GetBillingModelName(),
		outputCap: uint64(info.OutputReservation.OutputLimit), stream: info.IsStream}
	if !validScopedChatNativeWireBody(data, expected) {
		return refuse()
	}
	// No extension-owned body, URL, headers, transport, or replay callback is
	// retained in the actual send. Final pricing inspects this exact byte copy.
	native, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, origin+"/v1/chat/completions", io.NopCloser(bytes.NewReader(data)))
	if err != nil {
		return refuse()
	}
	native.ContentLength = int64(len(data))
	native.Header.Set("Content-Type", "application/json")
	native.Header.Set("Accept", "application/json")
	if info.IsStream {
		native.Header.Set("Accept", "text/event-stream")
	}
	native.Header.Set("Authorization", "Bearer "+info.ApiKey)
	if info.Organization != "" {
		native.Header.Set("OpenAI-Organization", info.Organization)
	}
	// Temporary inspection reader only; remove immediately before client.Do.
	native.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }
	if service.IsFundedLaneSession(info) {
		return native, fundedhttp.Client(), data, nil
	}
	return native, billingAdmissionNativeClient(), data, nil
}
