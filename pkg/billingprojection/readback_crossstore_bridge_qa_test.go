//go:build projection_crossstore_readback_qa

package billingprojection

import (
	"errors"
	"strings"
	"testing"
)

// MatchProjectionCaptureForCrossStoreQA compares actual observed tuples for one
// synthetic cohort. It intentionally does not construct VerifyCHRead, expose
// raw captured rows, attest ACLs, issue an ACK or qualify either transport.
func MatchProjectionCaptureForCrossStoreQA(cohort VerifyCohort, pg VerifyPGRead, capture ClickHouseReadbackCapture) (matched, identicalReplays int, err error) {
	if capture.state == nil || pg.State != VerifyReadExhausted ||
		!pg.Observed.same(cohort) || !capture.state.observed.same(cohort) ||
		len(cohort.ids) == 0 || len(pg.Rows) != len(cohort.ids) ||
		len(capture.state.rows) > VerifyMaxCHRows {
		return 0, 0, errors.New("synthetic projection capture or source incomplete")
	}
	wanted := make(map[string]Event, len(cohort.ids))
	for _, id := range cohort.ids {
		wanted[id] = Event{}
	}
	for _, row := range pg.Rows {
		previous, known := wanted[row.RequestID]
		if !known || previous != (Event{}) || row.Namespace != cohort.binding.Namespace || !validVerificationWire(row) {
			return 0, 0, errors.New("synthetic projection source tuple invalid")
		}
		wanted[row.RequestID] = row
	}
	seen := make(map[string]bool, len(wanted))
	replayed := 0
	for _, row := range capture.state.rows {
		source, known := wanted[row.RequestID]
		if !known || !validVerificationWire(row) || row != source {
			return 0, 0, errors.New("synthetic raw projection differs from committed source")
		}
		if seen[row.RequestID] {
			replayed++
		}
		seen[row.RequestID] = true
	}
	if len(seen) != len(wanted) {
		return 0, 0, errors.New("synthetic raw projection row missing")
	}
	return len(seen), replayed, nil
}

func TestCrossStoreCaptureMatcherDoesNotPromoteOrMaskMismatch(t *testing.T) {
	event := testProjectionEvent(t)
	cohort, err := NewVerifyCohort(VerifyOptions{
		Binding:    VerifyBinding{SinkID: "fixture", Namespace: event.Namespace, DestinationHash: strings.Repeat("a", 64)},
		RequestIDs: []string{event.RequestID},
	})
	if err != nil {
		t.Fatal("synthetic cohort construction failed")
	}
	pg := VerifyPGRead{Observed: cohort, State: VerifyReadExhausted, Rows: []Event{event}}
	changed := event
	changed.ActualQuota++
	if err := changed.Seal(); err != nil {
		t.Fatal("synthetic conflicting row setup failed")
	}
	extra := event
	extra.RequestID = "another-fixture"
	if err := extra.Seal(); err != nil {
		t.Fatal("synthetic unexpected row setup failed")
	}
	for _, tc := range []struct {
		name string
		rows []Event
		pg   VerifyPGRead
		fail bool
	}{
		{"matching-replay", []Event{event, event}, pg, false},
		{"missing", nil, pg, true},
		{"conflicting", []Event{event, changed}, pg, true},
		{"unexpected", []Event{event, extra}, pg, true},
		{"incomplete-PG", []Event{event}, VerifyPGRead{Observed: cohort, State: VerifyReadTruncated, Rows: []Event{event}}, true},
		{"duplicate-PG", []Event{event}, VerifyPGRead{Observed: cohort, State: VerifyReadExhausted, Rows: []Event{event, event}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capture := ClickHouseReadbackCapture{state: &clickHouseReadbackObservation{observed: cohort, rows: tc.rows}}
			n, dupe, err := MatchProjectionCaptureForCrossStoreQA(cohort, tc.pg, capture)
			if tc.fail && (err == nil || n != 0 || dupe != 0) {
				t.Fatal("partial or conflicting capture yielded evidence")
			}
			if !tc.fail && (err != nil || n != 1 || dupe != 1) {
				t.Fatal("identical raw replay sample not counted")
			}
		})
	}
}
