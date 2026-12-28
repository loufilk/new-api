package relay_timing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRelayTimingSamplePermille(t *testing.T) {
	for raw, want := range map[string]uint64{
		"": 0, "abc": 0, "-1": 0, "1001": 0, "0": 0, " 50 ": 50, "1000": 1000,
	} {
		assert.Equal(t, want, parseSamplePermille(raw), raw)
	}
}

func TestRelayTimingReportSeparatesStages(t *testing.T) {
	ingress := time.Now().Add(-20 * time.Millisecond)
	s := &Sample{
		ingress:              ingress,
		entered:              ingress.Add(6 * time.Millisecond),
		initialRouteSelected: ingress.Add(4 * time.Millisecond),
	}
	s.RecordBillingPreparation(time.Now().Add(-2 * time.Millisecond))
	report := s.Finish(http.StatusOK, false, ingress.Add(10*time.Millisecond), ingress.Add(15*time.Millisecond))
	require.NotNil(t, report.IngressToRelayMS)
	require.NotNil(t, report.IngressToRouteSelectionMS)
	require.NotNil(t, report.BillingPrepareMS)
	require.NotNil(t, report.IngressToFirstUpstreamEventMS)
	require.NotNil(t, report.IngressToFirstUsableOutputMS)
	assert.EqualValues(t, 6, *report.IngressToRelayMS)
	assert.EqualValues(t, 4, *report.IngressToRouteSelectionMS)
	assert.GreaterOrEqual(t, *report.BillingPrepareMS, int64(2))
	assert.EqualValues(t, 10, *report.IngressToFirstUpstreamEventMS)
	assert.EqualValues(t, 15, *report.IngressToFirstUsableOutputMS)
	failed := s.Finish(http.StatusServiceUnavailable, true, time.Time{}, ingress.Add(-time.Second))
	assert.Nil(t, failed.IngressToFirstUpstreamEventMS)
	assert.Nil(t, failed.IngressToFirstUsableOutputMS)
	assert.True(t, failed.RelayAPIError)
	assert.Equal(t, http.StatusServiceUnavailable, failed.Status)
}

func TestRelayTimingTracePreservesExistingRequestAndTrace(t *testing.T) {
	s := &Sample{entered: time.Now()}
	const private = "not-for-timing-logs"
	existingCalled := false
	ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { existingCalled = info.Reused },
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://local.invalid/path?key="+private, strings.NewReader(private))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+private)
	req.GetBody = nil // Match an admission policy that prohibits transparent replay.

	traced, finish := s.traceUpstream(req)
	require.NotNil(t, finish)
	assert.NotSame(t, req, traced)
	assert.Equal(t, req.Body, traced.Body)
	assert.Equal(t, req.ContentLength, traced.ContentLength)
	assert.Nil(t, traced.GetBody)
	assert.Equal(t, req.Header, traced.Header)
	assert.Equal(t, req.URL, traced.URL)
	trace := httptrace.ContextClientTrace(traced.Context())
	require.NotNil(t, trace)
	trace.GetConn("origin" + private)
	trace.GotConn(httptrace.GotConnInfo{Reused: true})
	trace.WroteRequest(httptrace.WroteRequestInfo{})
	trace.GotFirstResponseByte()
	header := make(http.Header)
	header.Set(common.RequestIdKey, private)
	finish(&http.Response{StatusCode: http.StatusOK, ProtoMajor: 2, Header: header})

	report := s.Finish(http.StatusOK, false, time.Time{}, time.Time{})
	require.Len(t, report.Upstreams, 1)
	upstream := report.Upstreams[0]
	digest := sha256.Sum256([]byte(private))
	assert.Equal(t, hex.EncodeToString(digest[:]), upstream.RequestIDHash)
	assert.True(t, upstream.RequestWritten)
	assert.True(t, upstream.FirstHeaderByte)
	assert.True(t, existingCalled)
	require.NotNil(t, upstream.ConnectionReused)
	assert.True(t, *upstream.ConnectionReused)
	assert.NotNil(t, upstream.GetConnectionMS)
	assert.NotNil(t, upstream.WrittenToHeadersMS)
	assert.NotNil(t, upstream.DispatchToResultMS)
	assert.Equal(t, 2, upstream.ProtocolMajor)
	assert.Equal(t, http.StatusOK, upstream.Status)
	encoded, err := common.Marshal(report)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), private)
	assert.NotContains(t, string(encoded), "local.invalid")
}

func TestRelayTimingCancellationBeforeHeaders(t *testing.T) {
	s := &Sample{entered: time.Now()}
	req, err := http.NewRequest(http.MethodPost, "https://example.invalid/", nil)
	require.NoError(t, err)
	traced, finish := s.traceUpstream(req)
	httptrace.ContextClientTrace(traced.Context()).WroteRequest(httptrace.WroteRequestInfo{})
	finish(nil)
	report := s.Finish(200, true, time.Time{}, time.Time{})
	require.Len(t, report.Upstreams, 1)
	upstream := report.Upstreams[0]
	assert.True(t, upstream.RequestWritten)
	assert.False(t, upstream.FirstHeaderByte)
	assert.Zero(t, upstream.Status)
	assert.Empty(t, upstream.RequestIDHash)
	assert.Nil(t, upstream.WrittenToHeadersMS)
}

func TestRelayTimingTraceBoundsRetriesAndOmitsMissedStages(t *testing.T) {
	s := &Sample{entered: time.Now()}
	req, err := http.NewRequest(http.MethodGet, "https://local.invalid", nil)
	require.NoError(t, err)
	for i := range maxUpstreamTraces + 2 {
		traced, finish := s.traceUpstream(req)
		if i >= maxUpstreamTraces {
			assert.Same(t, req, traced)
			assert.Nil(t, finish)
			continue
		}
		trace := httptrace.ContextClientTrace(traced.Context())
		trace.GetConn("fixture")
		trace.GotConn(httptrace.GotConnInfo{})
		trace.WroteRequest(httptrace.WroteRequestInfo{Err: errors.New("synthetic failure")})
		finish(nil)
	}
	report := s.Finish(http.StatusBadGateway, true, time.Time{}, time.Time{})
	assert.Equal(t, maxUpstreamTraces+2, report.UpstreamAttempts)
	require.Len(t, report.Upstreams, maxUpstreamTraces)
	assert.Nil(t, report.Upstreams[0].WrittenToHeadersMS)
	assert.Zero(t, report.Upstreams[0].Status)
	assert.False(t, report.Upstreams[0].RequestWritten)
	require.NotNil(t, report.Upstreams[0].ConnectionReused)
	assert.False(t, *report.Upstreams[0].ConnectionReused)
}

func TestSampleUsesOriginalBodyReadOnce(t *testing.T) {
	original := samplePermille
	samplePermille = func() uint64 { return 1000 }
	t.Cleanup(func() { samplePermille = original })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"messages":"private fixture"}`))
	common.SetContextKey(c, constant.ContextKeyGatewayIngressTime, time.Now())
	assert.Nil(t, Begin(c).Finish(200, false, time.Time{}, time.Time{}).BodyReadMS)
	_, err := common.GetBodyStorage(c)
	require.NoError(t, err)
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	require.NotNil(t, Begin(c).Finish(200, false, time.Time{}, time.Time{}).BodyReadMS)
	// A known value makes an accidental reset on a subsequent read observable.
	common.SetContextKey(c, constant.ContextKeyGatewayBodyReadMS, int64(54321))
	_, err = common.GetBodyStorage(c)
	require.NoError(t, err)
	report := Begin(c).Finish(200, false, time.Time{}, time.Time{})
	require.NotNil(t, report.BodyReadMS)
	assert.Equal(t, int64(54321), *report.BodyReadMS)
}

func TestRelayTimingSeparatesDNSFailureFromReusedConnection(t *testing.T) {
	for _, tc := range []struct {
		name          string
		reuse, redial bool
		want          bool
	}{
		{"lookup failed", false, false, true},
		{"reused after failed lookup", true, false, false},
		{"separate transport attempt", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Sample{entered: time.Now()}
			req, err := http.NewRequest(http.MethodPost, "https://private.invalid", nil)
			require.NoError(t, err)
			traced, finish := s.traceUpstream(req)
			hooks := httptrace.ContextClientTrace(traced.Context())
			hooks.GetConn("private.invalid")
			hooks.DNSStart(httptrace.DNSStartInfo{Host: "private.invalid"})
			hooks.DNSDone(httptrace.DNSDoneInfo{Err: errors.New("private.invalid lookup failure")})
			if tc.reuse {
				hooks.GotConn(httptrace.GotConnInfo{Reused: true})
			}
			if tc.redial {
				hooks.GetConn("second.invalid")
			}
			finish(nil)
			report := s.Finish(http.StatusBadGateway, true, time.Time{}, time.Time{})
			require.Len(t, report.Upstreams, 1)
			assert.Equal(t, tc.want, report.Upstreams[0].DNSFailed)
			assert.Equal(t, !tc.redial, report.Upstreams[0].DNSLookupMS != nil)
			data, err := common.Marshal(report)
			require.NoError(t, err)
			assert.NotContains(t, string(data), "private.invalid")
			assert.NotContains(t, string(data), "lookup failure")
		})
	}
}
