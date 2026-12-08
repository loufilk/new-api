package common

import (
	"context"
	"errors"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	BillingModeStrict     = "strict"
	BillingModeSpeedFirst = "speed_first"
)

// RequestBillingModeSnapshot belongs to one admitted request. Generation is
// the revision of the admission decision, not a reason to change an existing
// session or a persisted task when the default for new requests changes.
type RequestBillingModeSnapshot struct {
	Mode       string `json:"mode"`
	Generation int64  `json:"generation"`
}

func (s RequestBillingModeSnapshot) IsSpeed() bool {
	return s.Mode == BillingModeSpeedFirst
}

func (s RequestBillingModeSnapshot) Valid() bool {
	return (s.Mode == BillingModeStrict || s.Mode == BillingModeSpeedFirst) && s.Generation >= 0
}

type requestBillingModeKey struct{}
type requestBillingUnknownMarkerKey struct{}

// PinRequestBillingMode copies a server-selected mode into the request context.
// Reusing the same decision is harmless; a retry cannot replace an earlier pin.
func PinRequestBillingMode(ctx context.Context, snapshot RequestBillingModeSnapshot) (context.Context, error) {
	if ctx == nil || !snapshot.Valid() {
		return ctx, errors.New("invalid request billing mode")
	}
	if pinned, ok := LoadRequestBillingMode(ctx); ok {
		if pinned != snapshot {
			return ctx, errors.New("request billing mode is already pinned")
		}
		return ctx, nil
	}
	return context.WithValue(ctx, requestBillingModeKey{}, snapshot), nil
}

func LoadRequestBillingMode(ctx context.Context) (RequestBillingModeSnapshot, bool) {
	if ctx == nil {
		return RequestBillingModeSnapshot{}, false
	}
	snapshot, ok := ctx.Value(requestBillingModeKey{}).(RequestBillingModeSnapshot)
	return snapshot, ok && snapshot.Valid()
}

// RequestBillingMode preserves the startup-mode behavior for callers outside
// the request admission gate, including existing fixtures and maintenance work.
func RequestBillingMode(ctx context.Context) RequestBillingModeSnapshot {
	if snapshot, ok := LoadRequestBillingMode(ctx); ok {
		return snapshot
	}
	mode := BillingModeStrict
	if SpeedBillingEnabled() {
		mode = BillingModeSpeedFirst
	}
	return RequestBillingModeSnapshot{Mode: mode}
}

func RequestSpeedBillingEnabled(ctx context.Context) bool {
	return RequestBillingMode(ctx).IsSpeed()
}

func GinRequestBillingMode(c *gin.Context) RequestBillingModeSnapshot {
	if c == nil || c.Request == nil {
		return RequestBillingMode(nil)
	}
	return RequestBillingMode(c.Request.Context())
}

// WithRequestBillingUnknownMarker attaches the original admission owner's
// uncertainty marker without introducing a dependency on its storage backend.
func WithRequestBillingUnknownMarker(ctx context.Context, marker func(context.Context, string) error) context.Context {
	return context.WithValue(ctx, requestBillingUnknownMarkerKey{}, marker)
}

// MarkRequestBillingUnknown keeps an ambiguous upstream/settlement outcome
// from releasing its admission owner. Client cancellation cannot erase that
// responsibility; the marker receives an independently bounded context.
func MarkRequestBillingUnknown(ctx context.Context, reason string) error {
	if ctx == nil {
		return nil
	}
	marker, ok := ctx.Value(requestBillingUnknownMarkerKey{}).(func(context.Context, string) error)
	if !ok || marker == nil {
		return nil
	}
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	return marker(bounded, reason)
}
