package model

import (
	"errors"
	"regexp"
	"slices"

	"github.com/QuantumNous/new-api/pkg/billingprojection"
)

const maxBillingProjectionVerificationIDs = 128

// Same bounded request-ID grammar as the existing public projection wire.
var verificationProjectionRequestID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)
var errBillingProjectionVerificationSource = errors.New("unqualified offline projection source sample")

// offlineBillingProjectionSourceSample is a locally consistent candidate from
// supplied values, NOT a read receipt or an assertion of source completeness.
// No PG-private digest, Key ID, endpoint, credentials, or raw model rows escape
// this building step. Keep the entire candidate private to the verifier.
// A later trusted adapter must independently qualify the PG snapshot before
// handing it to the ClickHouse comparison as observed or exhausted evidence.
type offlineBillingProjectionSourceSample struct {
	sinkID     string
	target     billingprojection.ClickHouseTarget
	requestIDs []string
	rows       []billingprojection.Event
}

func (offlineBillingProjectionSourceSample) String() string {
	return "offline projection source sample (redacted)"
}
func (s offlineBillingProjectionSourceSample) GoString() string { return s.String() }

// validateOfflineBillingProjectionSource accepts only a fixed list of explicit
// original IDs and a separately supplied sink row for a typed canonical target.
// The reader must later fetch the actual sink row and all matching events from
// one independently authenticated committed read-only snapshot. Fabricated but
// coherent values cannot be distinguished here. No I/O, caller, or attestation.
func validateOfflineBillingProjectionSource(sinkID string, target billingprojection.ClickHouseTarget, ids []string, bound BillingProjectionSink, events []BillingProjectionEvent) (offlineBillingProjectionSourceSample, error) {
	if !projectionSinkName.MatchString(sinkID) || bound.SinkID != sinkID ||
		!projectionDigest.MatchString(target.DestinationHash()) || bound.DestinationHash != target.DestinationHash() ||
		len(ids) < 1 || len(ids) > maxBillingProjectionVerificationIDs || len(events) != len(ids) {
		return offlineBillingProjectionSourceSample{}, errBillingProjectionVerificationSource
	}
	selected := make(map[string]billingprojection.Event, len(ids))
	for _, id := range ids {
		if _, duplicate := selected[id]; duplicate || !verificationProjectionRequestID.MatchString(id) {
			return offlineBillingProjectionSourceSample{}, errBillingProjectionVerificationSource
		}
		selected[id] = billingprojection.Event{}
	}
	for _, pg := range events {
		previous, requested := selected[pg.RequestID]
		if !requested || previous != (billingprojection.Event{}) || !pg.valid() {
			return offlineBillingProjectionSourceSample{}, errBillingProjectionVerificationSource
		}
		// Match the existing writer's wire tuple, not the PG-private source hash.
		// PG's original Key binding never enters that tuple.
		wire := billingprojection.Event{Namespace: target.Namespace(), RequestID: pg.RequestID, UserID: pg.UserID,
			Source: pg.Source, ActualQuota: pg.ActualQuota, SettledAt: pg.SettledAt, Version: pg.Version}
		if err := wire.Seal(); err != nil {
			return offlineBillingProjectionSourceSample{}, errBillingProjectionVerificationSource
		}
		selected[pg.RequestID] = wire
	}
	ordered := slices.Clone(ids)
	slices.Sort(ordered)
	rows := make([]billingprojection.Event, 0, len(ordered))
	for _, id := range ordered {
		rows = append(rows, selected[id])
	}
	return offlineBillingProjectionSourceSample{sinkID: bound.SinkID, target: target, requestIDs: ordered, rows: rows}, nil
}
