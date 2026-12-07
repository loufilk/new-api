package billingprojection

import (
	"context"
	"errors"
	"regexp"
	"slices"
)

const (
	VerifyMaxRequestIDs = 128
	// VerifyMaxCHRows bounds work even when raw ClickHouse contains replays.
	// A later adapter must detect truncation, not silently SELECT this prefix.
	VerifyMaxCHRows = 4096
)

var (
	verifySinkID          = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
	verifyDestinationHash = regexp.MustCompile(`^[a-f0-9]{64}$`)

	ErrVerifyScope      = errors.New("invalid projection verification cohort")
	ErrVerifyUnbound    = errors.New("projection verification read binding did not match")
	ErrVerifyIncomplete = errors.New("projection verification read not qualified or incomplete")
	ErrVerifyMissing    = errors.New("projection verification samples missing")
	ErrVerifyUnexpected = errors.New("projection verification returned an unexpected sample")
	ErrVerifyMalformed  = errors.New("projection verification sample does not match the wire grammar or hash")
	ErrVerifyPGRepeat   = errors.New("projection verification repeated an immutable source sample")
	ErrVerifyConflict   = errors.New("projection verification observed differing sample tuples")
)

// VerifyBinding pins an approved immutable PG sink registration and its
// analytical destination/namespace. It contains no credential or server URL.
// Construct expected and observed pins independently; their equality is not an
// attestation that the databases or adapters addressed the intended objects.
type VerifyBinding struct {
	SinkID          string
	Namespace       string
	DestinationHash string
}

func (VerifyBinding) String() string     { return "projection verification binding (redacted)" }
func (b VerifyBinding) GoString() string { return b.String() }

// VerifyOptions are explicit operator-supplied sample selection, not an
// instruction to query general history. No empty or wildcard cohort is allowed.
type VerifyOptions struct {
	Binding    VerifyBinding
	RequestIDs []string
}

func (VerifyOptions) String() string     { return "projection verification options (redacted)" }
func (o VerifyOptions) GoString() string { return o.String() }

// VerifyCohort is an immutable canonicalized selection. Construct each read's
// observed cohort from its actual independently checked binding and selectors,
// not by echoing an expected cohort. The zero value is unqualified.
type VerifyCohort struct {
	binding VerifyBinding
	ids     []string
}

func NewVerifyCohort(options VerifyOptions) (VerifyCohort, error) {
	if !verifySinkID.MatchString(options.Binding.SinkID) || !identifier.MatchString(options.Binding.Namespace) ||
		!verifyDestinationHash.MatchString(options.Binding.DestinationHash) || len(options.RequestIDs) < 1 || len(options.RequestIDs) > VerifyMaxRequestIDs {
		return VerifyCohort{}, ErrVerifyScope
	}
	ids := slices.Clone(options.RequestIDs)
	for _, id := range ids {
		if !requestID.MatchString(id) {
			return VerifyCohort{}, ErrVerifyScope
		}
	}
	slices.Sort(ids)
	for i := 1; i < len(ids); i++ {
		if ids[i-1] == ids[i] {
			return VerifyCohort{}, ErrVerifyScope
		}
	}
	return VerifyCohort{binding: options.Binding, ids: ids}, nil
}

func (c VerifyCohort) Binding() VerifyBinding { return c.binding }
func (c VerifyCohort) RequestIDs() []string   { return slices.Clone(c.ids) }
func (VerifyCohort) String() string           { return "projection verification cohort (redacted)" }
func (c VerifyCohort) GoString() string       { return c.String() }

func (c VerifyCohort) same(other VerifyCohort) bool {
	return c.binding == other.binding && slices.Equal(c.ids, other.ids)
}

// VerifyReadState describes a trusted reader's exhaustion observation, not an
// attestation minted by this pure verifier. Zero, partial reads, uncertain
// provenance, and an exceeded row or byte budget are never eligible.
type VerifyReadState uint8

const (
	VerifyReadUnqualified VerifyReadState = iota
	VerifyReadExhausted
	VerifyReadTruncated
)

// VerifyRead contains the independently observed binding/selection and the
// complete typed rows for that selection. PG rows must be mapped only from
// validated committed immutable events; the PG-private hash and Key ID are not
// wire fields and do not belong here. CH rows are observations from the raw
// append-only table, not an aggregate, canonical view or delivery ACK.
type VerifyRead struct {
	Observed VerifyCohort
	State    VerifyReadState
	Rows     []Event
}

func (VerifyRead) String() string     { return "projection verification read (redacted)" }
func (r VerifyRead) GoString() string { return r.String() }

// Keep the two roles distinct at the verification boundary. Neither type
// authenticates observations. Concrete readers must independently establish
// provenance before returning an exhausted observation. The optional ClickHouse
// capture client is not a port and cannot return qualified evidence.
type VerifyPGRead VerifyRead
type VerifyCHRead VerifyRead

func (VerifyPGRead) String() string     { return "projection verification PG read (redacted)" }
func (r VerifyPGRead) GoString() string { return r.String() }
func (VerifyCHRead) String() string     { return "projection verification CH read (redacted)" }
func (r VerifyCHRead) GoString() string { return r.String() }

// Separately authorized adapters have only fixed-purpose read methods.
// They must check their own source/destination identity, use finite deadlines
// and bounded complete reads, and mark uncertainty rather than echo bindings.
// This pure source unit never invokes either port. The optional concrete
// ClickHouse client has separate explicit inventory and activation requirements.
type VerifyPGReadPort interface {
	ReadCommittedProjectionSample(context.Context, VerifyCohort) (VerifyPGRead, error)
}

type VerifyCHReadPort interface {
	ReadRawProjectionSample(context.Context, VerifyCohort) (VerifyCHRead, error)
}

// VerifyResult is aggregate-only and scoped to an explicit sample. Its success
// is not a cross-store snapshot, continuous audit, or full delivery/ledger proof.
// A zero result cannot indicate success; every failed comparison returns zero.
type VerifyResult struct {
	ComparedIDs        int
	IdenticalCHReplays int
}

// VerifySample compares in-memory evidence only. Recompute the existing public
// wire hash on both sides and compare the WHOLE tuple, not just hashes or
// aggregates. PG's per-request key must be unique. CH may repeat the identical
// tuple, but conflicting, corrupt, missing, extra and incomplete rows fail.
func VerifySample(cohort VerifyCohort, source VerifyPGRead, observed VerifyCHRead) (VerifyResult, error) {
	if len(cohort.ids) == 0 {
		return VerifyResult{}, ErrVerifyScope
	}
	if !cohort.same(source.Observed) || !cohort.same(observed.Observed) {
		return VerifyResult{}, ErrVerifyUnbound
	}
	if source.State != VerifyReadExhausted || observed.State != VerifyReadExhausted ||
		len(source.Rows) > VerifyMaxRequestIDs || len(observed.Rows) > VerifyMaxCHRows {
		return VerifyResult{}, ErrVerifyIncomplete
	}
	want := make(map[string]Event, len(cohort.ids))
	for _, id := range cohort.ids {
		want[id] = Event{}
	}
	for _, row := range source.Rows {
		if !validVerificationWire(row) {
			return VerifyResult{}, ErrVerifyMalformed
		}
		previous, requested := want[row.RequestID]
		if !requested || row.Namespace != cohort.binding.Namespace {
			return VerifyResult{}, ErrVerifyUnexpected
		}
		if previous != (Event{}) {
			return VerifyResult{}, ErrVerifyPGRepeat
		}
		want[row.RequestID] = row
	}
	if len(source.Rows) != len(cohort.ids) {
		return VerifyResult{}, ErrVerifyMissing
	}
	seen := make(map[string]struct{}, len(cohort.ids))
	replays := 0
	for _, row := range observed.Rows {
		if !validVerificationWire(row) {
			return VerifyResult{}, ErrVerifyMalformed
		}
		expected, requested := want[row.RequestID]
		if !requested || row.Namespace != cohort.binding.Namespace {
			return VerifyResult{}, ErrVerifyUnexpected
		}
		if expected != row {
			return VerifyResult{}, ErrVerifyConflict
		}
		if _, duplicate := seen[row.RequestID]; duplicate {
			replays++
		}
		seen[row.RequestID] = struct{}{}
	}
	if len(seen) != len(cohort.ids) {
		return VerifyResult{}, ErrVerifyMissing
	}
	return VerifyResult{ComparedIDs: len(cohort.ids), IdenticalCHReplays: replays}, nil
}

func validVerificationWire(row Event) bool {
	hash := row.PayloadHash
	// Seal overwrites only its local value-copy; do not repair observed data.
	return row.Seal() == nil && hash == row.PayloadHash
}
