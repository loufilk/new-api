package billingprojection

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// Synthetic typed declarations only: no PG/CH client, network, DDL or exporter.
func verifyFixtureOptions() VerifyOptions {
	return VerifyOptions{
		Binding:    VerifyBinding{SinkID: "sample_pinned_sink", Namespace: "cohort_private", DestinationHash: strings.Repeat("a", 64)},
		RequestIDs: []string{"private-fixture-z", "private-fixture-a"},
	}
}

func verifyFixtureReadPair(t *testing.T, opt VerifyOptions) (VerifyCohort, VerifyPGRead, VerifyCHRead) {
	t.Helper()
	bound, err := NewVerifyCohort(opt)
	if err != nil {
		t.Fatal("invalid cohort fixture")
	}
	rows := make([]Event, 0, len(opt.RequestIDs))
	for i, id := range opt.RequestIDs {
		row := Event{Namespace: opt.Binding.Namespace, RequestID: id, UserID: i + 11, Source: "wallet", ActualQuota: int64(i * 17), SettledAt: 1764547501, Version: 1}
		if i%2 == 1 {
			row.Source = "subscription"
		}
		if err := row.Seal(); err != nil {
			t.Fatal("invalid wire fixture")
		}
		rows = append(rows, row)
	}
	// Simulate independently built read receipts rather than a shared mutable
	// options object. Actual independent adapter/DB identity remains untested.
	pgBound, err := NewVerifyCohort(opt)
	if err != nil {
		t.Fatal("invalid source fixture")
	}
	chBound, err := NewVerifyCohort(opt)
	if err != nil {
		t.Fatal("invalid destination fixture")
	}
	return bound, VerifyPGRead{Observed: pgBound, State: VerifyReadExhausted, Rows: rows},
		VerifyCHRead{Observed: chBound, State: VerifyReadExhausted, Rows: append([]Event(nil), rows...)}
}

func TestVerifySampleExactCohortAndIdenticalReplays(t *testing.T) {
	opts := verifyFixtureOptions()
	cohort, pg, ch := verifyFixtureReadPair(t, opts)
	ch.Rows = []Event{ch.Rows[1], ch.Rows[0], ch.Rows[1], ch.Rows[0]}
	opts.RequestIDs[0] = "mutated-after-capture"
	copied := cohort.RequestIDs()
	copied[0] = "mutated-copy"
	got, err := VerifySample(cohort, pg, ch)
	if err != nil || got != (VerifyResult{ComparedIDs: 2, IdenticalCHReplays: 2}) {
		t.Fatalf("valid exact samples must match, aggregate=%+v error=%v", got, err)
	}
}

func TestNewVerifyCohortRequiresExplicitBoundDistinctIDs(t *testing.T) {
	for _, bad := range []func(*VerifyOptions){
		func(o *VerifyOptions) { o.RequestIDs = nil },
		func(o *VerifyOptions) { o.RequestIDs = []string{""} },
		func(o *VerifyOptions) { o.RequestIDs = []string{"*"} },
		func(o *VerifyOptions) { o.RequestIDs = []string{"a\n"} },
		func(o *VerifyOptions) { o.RequestIDs = []string{strings.Repeat("x", 65)} },
		func(o *VerifyOptions) { o.RequestIDs = []string{"a", "b", "a"} },
		func(o *VerifyOptions) { o.RequestIDs = make([]string, VerifyMaxRequestIDs+1) },
		func(o *VerifyOptions) { o.Binding.SinkID = "" },
		func(o *VerifyOptions) { o.Binding.Namespace = "wrong/ns" },
		func(o *VerifyOptions) { o.Binding.DestinationHash = "https://private-dsn.example" },
		func(o *VerifyOptions) { o.Binding.DestinationHash = strings.Repeat("F", 64) },
	} {
		opt := verifyFixtureOptions()
		bad(&opt)
		if cohort, err := NewVerifyCohort(opt); !errors.Is(err, ErrVerifyScope) || len(cohort.RequestIDs()) != 0 {
			t.Fatal("invalid scope yielded part of a verification cohort")
		}
	}
	for _, n := range []int{1, VerifyMaxRequestIDs} {
		opt := verifyFixtureOptions()
		opt.RequestIDs = make([]string, n)
		for i := range opt.RequestIDs {
			opt.RequestIDs[i] = fmt.Sprintf("sample:%d", i)
		}
		cohort, pg, ch := verifyFixtureReadPair(t, opt)
		if got, err := VerifySample(cohort, pg, ch); err != nil || got.ComparedIDs != n {
			t.Fatalf("valid boundary failed: n=%d error=%v", n, err)
		}
	}
}

func TestVerifySampleRequiresIndependentMatchingBindingsAndReadCompleteness(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*VerifyOptions)
	}{
		{"sink", func(o *VerifyOptions) { o.Binding.SinkID = "other-sink" }},
		{"namespace", func(o *VerifyOptions) { o.Binding.Namespace = "other_namespace" }},
		{"destination", func(o *VerifyOptions) { o.Binding.DestinationHash = strings.Repeat("b", 64) }},
		{"selectors", func(o *VerifyOptions) { o.RequestIDs = []string{"private-fixture-a", "different-id"} }},
		{"subset", func(o *VerifyOptions) { o.RequestIDs = []string{"private-fixture-a"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opt := verifyFixtureOptions()
			cohort, pg, ch := verifyFixtureReadPair(t, opt)
			tc.mutate(&opt)
			another, err := NewVerifyCohort(opt)
			if err != nil {
				t.Fatal("invalid mismatched fixture")
			}
			wrongPG, wrongCH := pg, ch
			wrongPG.Observed, wrongCH.Observed = another, another
			for _, reads := range []struct {
				pg VerifyPGRead
				ch VerifyCHRead
			}{{wrongPG, ch}, {pg, wrongCH}, {wrongPG, wrongCH}} {
				if got, err := VerifySample(cohort, reads.pg, reads.ch); !errors.Is(err, ErrVerifyUnbound) || got != (VerifyResult{}) {
					t.Fatal("binding/selector mismatch passed exact same rows")
				}
			}
		})
	}
	cohort, pg, ch := verifyFixtureReadPair(t, verifyFixtureOptions())
	if _, err := VerifySample(VerifyCohort{}, pg, ch); !errors.Is(err, ErrVerifyScope) {
		t.Fatal("zero-value selection passed")
	}
	if _, err := VerifySample(cohort, VerifyPGRead{}, ch); !errors.Is(err, ErrVerifyUnbound) {
		t.Fatal("unbound source evidence passed")
	}
	if _, err := VerifySample(cohort, pg, VerifyCHRead{}); !errors.Is(err, ErrVerifyUnbound) {
		t.Fatal("unbound destination evidence passed")
	}
	for _, state := range []VerifyReadState{VerifyReadUnqualified, VerifyReadTruncated, VerifyReadState(99)} {
		badPG, badCH := pg, ch
		badPG.State, badCH.State = state, state
		if got, err := VerifySample(cohort, badPG, ch); !errors.Is(err, ErrVerifyIncomplete) || got != (VerifyResult{}) {
			t.Fatal("apparently complete rows hid an incomplete source read")
		}
		if got, err := VerifySample(cohort, pg, badCH); !errors.Is(err, ErrVerifyIncomplete) || got != (VerifyResult{}) {
			t.Fatal("apparently complete rows hid an incomplete destination read")
		}
	}
}

func TestVerifySampleRejectsMissingExtraDuplicateSourceAndBudgetOverflow(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*VerifyPGRead, *VerifyCHRead)
		want   error
	}{
		{"no source rows", func(pg *VerifyPGRead, _ *VerifyCHRead) { pg.Rows = nil }, ErrVerifyMissing},
		{"no destination rows", func(_ *VerifyPGRead, ch *VerifyCHRead) { ch.Rows = nil }, ErrVerifyMissing},
		{"missing source ID", func(pg *VerifyPGRead, _ *VerifyCHRead) { pg.Rows = pg.Rows[:1] }, ErrVerifyMissing},
		{"missing destination ID disguised by replay", func(_ *VerifyPGRead, ch *VerifyCHRead) { ch.Rows[1] = ch.Rows[0] }, ErrVerifyMissing},
		{"PG duplicate", func(pg *VerifyPGRead, _ *VerifyCHRead) { pg.Rows[1] = pg.Rows[0] }, ErrVerifyPGRepeat},
		{"source beyond maximum", func(pg *VerifyPGRead, _ *VerifyCHRead) { pg.Rows = make([]Event, VerifyMaxRequestIDs+1) }, ErrVerifyIncomplete},
		{"destination beyond maximum", func(_ *VerifyPGRead, ch *VerifyCHRead) { ch.Rows = make([]Event, VerifyMaxCHRows+1) }, ErrVerifyIncomplete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cohort, pg, ch := verifyFixtureReadPair(t, verifyFixtureOptions())
			tc.mutate(&pg, &ch)
			if got, err := VerifySample(cohort, pg, ch); !errors.Is(err, tc.want) || got != (VerifyResult{}) {
				t.Fatalf("unexpected outcome for incomplete sample: aggregate=%+v error=%v", got, err)
			}
		})
	}
	cohort, pg, ch := verifyFixtureReadPair(t, verifyFixtureOptions())
	for _, field := range []string{"request_id", "namespace"} {
		extra := ch.Rows[0]
		if field == "request_id" {
			extra.RequestID = "additional-id"
		} else {
			extra.Namespace = "another_namespace"
		}
		if err := extra.Seal(); err != nil {
			t.Fatal("invalid extra row fixture")
		}
		pgWithExtra, chWithExtra := pg, ch
		pgWithExtra.Rows = append(pgWithExtra.Rows, extra)
		chWithExtra.Rows = append(chWithExtra.Rows, extra)
		if got, err := VerifySample(cohort, pgWithExtra, ch); !errors.Is(err, ErrVerifyUnexpected) || got != (VerifyResult{}) {
			t.Fatal("extra source row incorrectly accepted")
		}
		if got, err := VerifySample(cohort, pg, chWithExtra); !errors.Is(err, ErrVerifyUnexpected) || got != (VerifyResult{}) {
			t.Fatal("extra destination row incorrectly accepted")
		}
	}
}

func TestVerifySampleRecomputesHashAndComparesWholeTuple(t *testing.T) {
	for _, change := range []func(*Event){
		func(e *Event) { e.UserID++ },
		func(e *Event) { e.Source = "subscription" },
		func(e *Event) { e.ActualQuota++ },
		func(e *Event) { e.SettledAt++ },
	} {
		cohort, pg, ch := verifyFixtureReadPair(t, verifyFixtureOptions())
		changed := ch.Rows[0]
		change(&changed)
		ch.Rows[0] = changed
		if got, err := VerifySample(cohort, pg, ch); !errors.Is(err, ErrVerifyMalformed) || got != (VerifyResult{}) {
			t.Fatal("isolated mismatch with stale hash passed")
		}
		if err := changed.Seal(); err != nil {
			t.Fatal("valid changed tuple fixture could not seal")
		}
		ch.Rows[0] = changed
		if got, err := VerifySample(cohort, pg, ch); !errors.Is(err, ErrVerifyConflict) || got != (VerifyResult{}) {
			t.Fatal("independently valid but unequal tuple passed")
		}
	}
	for _, bad := range []func(*Event){
		func(e *Event) { e.Version = 2 },
		func(e *Event) { e.UserID = 0 },
		func(e *Event) { e.ActualQuota = -1 },
		func(e *Event) { e.SettledAt = 0 },
		func(e *Event) { e.Source = "unknown" },
		func(e *Event) { e.PayloadHash = "" },
		func(e *Event) { e.PayloadHash = strings.Repeat("f", 64) },
	} {
		cohort, pg, ch := verifyFixtureReadPair(t, verifyFixtureOptions())
		bad(&pg.Rows[0])
		bad(&ch.Rows[0])
		if got, err := VerifySample(cohort, pg, ch); !errors.Is(err, ErrVerifyMalformed) || got != (VerifyResult{}) {
			t.Fatal("equal malformed input incorrectly passed")
		}
	}
}

func TestVerifySampleRejectsBalancedDifferences(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func([]Event)
		want   error
	}{
		{"equal count and total but different ID", func(rows []Event) {
			rows[0].RequestID = "balanced-fixture-other-id"
		}, ErrVerifyUnexpected},
		{"equal count and total but different per-ID quota", func(rows []Event) {
			rows[0].ActualQuota, rows[1].ActualQuota = rows[1].ActualQuota, rows[0].ActualQuota
		}, ErrVerifyConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cohort, pg, ch := verifyFixtureReadPair(t, verifyFixtureOptions())
			tc.mutate(ch.Rows)
			for i := range ch.Rows {
				if err := ch.Rows[i].Seal(); err != nil {
					t.Fatal("invalid balanced synthetic fixture")
				}
			}
			if len(ch.Rows) != len(pg.Rows) || ch.Rows[0].ActualQuota+ch.Rows[1].ActualQuota != pg.Rows[0].ActualQuota+pg.Rows[1].ActualQuota {
				t.Fatal("fixture must preserve count and total quota")
			}
			got, err := VerifySample(cohort, pg, ch)
			if !errors.Is(err, tc.want) || got != (VerifyResult{}) {
				t.Fatal("matching aggregate totals masked a per-ID difference")
			}
		})
	}
}

func TestVerifySampleDiagnosticFormsRedactEvidence(t *testing.T) {
	opt := verifyFixtureOptions()
	cohort, pg, ch := verifyFixtureReadPair(t, opt)
	ch.Rows[0].PayloadHash = "PRIVATE-sealed-bad-row"
	result, err := VerifySample(cohort, pg, ch)
	if err == nil || result != (VerifyResult{}) {
		t.Fatal("malformed evidence must fail before emitting any result")
	}
	for _, f := range []string{"%v", "%+v", "%#v"} {
		for _, v := range []any{opt.Binding, opt, cohort, VerifyRead(pg), pg, ch, err, result} {
			formatted := fmt.Sprintf(f, v)
			for _, private := range []string{opt.Binding.SinkID, opt.Binding.Namespace, opt.Binding.DestinationHash, opt.RequestIDs[0], pg.Rows[0].PayloadHash, ch.Rows[0].PayloadHash} {
				if strings.Contains(formatted, private) {
					t.Fatal("diagnostics disclosed evidence values")
				}
			}
		}
	}
}
