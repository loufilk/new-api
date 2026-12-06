package model

import (
	"strconv"
	"testing"
)

// These cases must fail before any database access. A nil transaction is
// intentional: this regression uses no DSN, driver, network, or database fixture.
func TestBillingProjectionGuardRejectsInputBeforeDatabase(t *testing.T) {
	oversized := make([]BillingProjectionEvent, 129)
	lateDuplicate := make([]BillingProjectionEvent, 128)
	for i := range oversized {
		oversized[i] = BillingProjectionEvent{RequestID: "synthetic-" + strconv.Itoa(i), PayloadHash: "synthetic"}
	}
	copy(lateDuplicate, oversized[:128])
	lateDuplicate[127].RequestID = lateDuplicate[0].RequestID

	tests := []struct {
		name   string
		events []BillingProjectionEvent
		want   string
	}{
		{name: "empty", want: "projection guard batch must be between 1 and 128"},
		{name: "over_limit", events: oversized, want: "projection guard batch must be between 1 and 128"},
		{
			name: "duplicate",
			events: []BillingProjectionEvent{
				{RequestID: "synthetic-duplicate", PayloadHash: "synthetic-a"},
				{RequestID: "synthetic-duplicate", PayloadHash: "synthetic-b"},
			},
			want: "duplicate billing projection guard request",
		},
		{name: "duplicate_at_limit", events: lateDuplicate, want: "duplicate billing projection guard request"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if recovered := recover(); recovered != nil {
					t.Fatalf("invalid-input handling panicked before returning: %v", recovered)
				}
			}()
			fresh, err := claimBillingProjectionGuards(nil, tt.events)
			if err == nil || err.Error() != tt.want {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
			if fresh != nil {
				t.Fatalf("invalid input returned a non-nil claim set: %v", fresh)
			}
		})
	}
}
