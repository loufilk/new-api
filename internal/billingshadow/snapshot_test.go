package billingshadow

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

type fixtureOwner struct {
	RequestID          string
	State              string
	Amount             int64
	TokenFingerprint   string `json:"-"`
	SettlementRecovery string `json:"-"`
}

func owners() []fixtureOwner {
	return []fixtureOwner{
		{"synthetic-a", "held_v2", 10, "private-fingerprint-a", "private-recovery-a"},
		{"synthetic-b", "settled", 20, "private-fingerprint-b", "private-recovery-b"},
		{"synthetic-c", "refunded", 30, "private-fingerprint-c", "private-recovery-c"},
		{"synthetic-d", "future_unknown", 40, "private-fingerprint-d", "private-recovery-d"},
	}
}

func mustSnapshot(t *testing.T, input any) *Snapshot {
	t.Helper()
	s, err := NewSnapshot(input)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func pages(t *testing.T, s *Snapshot, size int) []Page {
	t.Helper()
	var result []Page
	c := s.Start()
	for {
		p, err := s.CopyPage(c, size)
		if err != nil {
			t.Fatal(err)
		}
		result = append(result, p)
		c = p.Next()
		if s.Done(c) {
			return result
		}
	}
}

func TestFrozenRestartAndNonterminalCoverage(t *testing.T) {
	rows := owners()
	s := mustSnapshot(t, rows)
	original := pages(t, s, 1)
	if got := original[0].Counts(); got.Scanned != 1 || got.Nonterminal != 1 || got.Settled != 0 || got.Refunded != 0 || s.Done(original[0].Next()) {
		t.Fatal("nonterminal-only page must advance, not end traversal")
	}
	if err := s.VerifyTraversal(original); err != nil {
		t.Fatal(err)
	}
	rebuilt := mustSnapshot(t, append([]fixtureOwner{}, rows...))
	if rebuilt.Start() != s.Start() {
		t.Fatal("identical reconstructed source must preserve checkpoint")
	}
	resumed, err := rebuilt.CopyPage(original[0].Next(), 2)
	if err != nil || resumed.Counts() != (Counts{Scanned: 2, Settled: 1, Refunded: 1}) {
		t.Fatalf("restart: counts=%+v error=%v", resumed.Counts(), err)
	}
	// Source mutation does not mutate the owned snapshot, but invalidates a
	// checkpoint when that changed source is used to reconstruct a new one.
	rows[0].SettlementRecovery = "changed-hidden-evidence"
	rows[1].Amount++
	if err := s.VerifyTraversal(original); err != nil {
		t.Fatal("caller mutation reached detached snapshot")
	}
	changed := mustSnapshot(t, rows)
	if _, err := changed.CopyPage(original[0].Next(), 1); err != ErrCursor {
		t.Fatal("old-ID changes must invalidate resume, even before the cursor")
	}
	if err := rebuilt.VerifyTraversal([]Page{original[1], original[2], original[3]}); err != ErrCoverage {
		t.Fatal("a resumed suffix alone must not claim complete coverage")
	}
}

func TestTraversalRejectsMissingRepeatedReorderedAndTamperedPages(t *testing.T) {
	s := mustSnapshot(t, owners())
	p := pages(t, s, 1)
	for name, candidate := range map[string][]Page{
		"missing-first": p[1:], "missing-last": p[:3], "empty": nil,
		"skip-middle": {p[0], p[2], p[3]},
		"repeat":      {p[0], p[1], p[1], p[2], p[3]},
		"reorder":     {p[0], p[2], p[1], p[3]},
	} {
		t.Run(name, func(t *testing.T) {
			if s.VerifyTraversal(candidate) != ErrCoverage {
				t.Fatal("bad traversal accepted")
			}
		})
	}
	bad := p[1]
	bad.copies = append([]owner(nil), bad.copies...)
	bad.copies[0] = cloneOwner(bad.copies[0])
	bad.copies[0].value.FieldByName("TokenFingerprint").SetString("tampered")
	if s.VerifyPage(bad) != ErrPage {
		t.Fatal("exact values must be checked, not just stored hashes/counts")
	}
	bad = p[1]
	bad.counts.Refunded++
	if s.VerifyPage(bad) != ErrPage {
		t.Fatal("tampered counters accepted")
	}
	for _, cursor := range []Cursor{{}, {Offset: -1}, {Offset: MaxSnapshotRows + 1}, {Snapshot: s.Start().Snapshot, Offset: 1}} {
		if _, err := s.CopyPage(cursor, 1); err != ErrCursor || s.Done(cursor) {
			t.Fatal("invalid checkpoint accepted")
		}
	}
	for _, size := range []int{-1, 0, MaxPageRows + 1} {
		if _, err := s.CopyPage(s.Start(), size); err != ErrPage {
			t.Fatal("unbounded page accepted")
		}
	}
}

func TestNilUnknownAndEmptyAreDistinct(t *testing.T) {
	var nilRows []fixtureOwner
	for _, input := range []any{nil, nilRows, &[]fixtureOwner{}, []string{}, []struct{ RequestID string }{}} {
		if _, err := NewSnapshot(input); err != ErrSnapshot {
			t.Fatal("unknown/untyped input accepted")
		}
	}
	for _, s := range []*Snapshot{nil, {}} {
		if s.Start() != (Cursor{}) || s.Done(Cursor{}) || s.VerifyTraversal(nil) != ErrCoverage {
			t.Fatal("zero snapshot must not certify anything")
		}
		if _, err := s.CopyPage(Cursor{}, 1); err != ErrCursor {
			t.Fatal("zero snapshot accepted cursor")
		}
	}
	empty := mustSnapshot(t, []fixtureOwner{})
	p := pages(t, empty, 1)
	if !empty.Done(empty.Start()) || empty.VerifyTraversal(p) != nil || p[0].Counts() != (Counts{}) {
		t.Fatal("explicitly empty source should have one verifiable zero page")
	}
	if empty.VerifyTraversal(append(p, p[0])) != ErrCoverage {
		t.Fatal("repeated empty page accepted")
	}
}

func TestRejectsDuplicateUnorderedUnsupportedAndOversizedInput(t *testing.T) {
	for name, modify := range map[string]func([]fixtureOwner){
		"duplicate":     func(r []fixtureOwner) { r[1].RequestID = r[0].RequestID },
		"unordered":     func(r []fixtureOwner) { r[0], r[1] = r[1], r[0] },
		"missing-id":    func(r []fixtureOwner) { r[0].RequestID = "" },
		"null-id":       func(r []fixtureOwner) { r[0].RequestID = "a\x00" },
		"trimmed-id":    func(r []fixtureOwner) { r[0].RequestID = " a" },
		"invalid-utf8":  func(r []fixtureOwner) { r[0].RequestID = "\xff" },
		"id-size":       func(r []fixtureOwner) { r[0].RequestID = strings.Repeat("a", 65) },
		"state-size":    func(r []fixtureOwner) { r[0].State = strings.Repeat("a", 25) },
		"missing-state": func(r []fixtureOwner) { r[0].State = "" },
		"row-size":      func(r []fixtureOwner) { r[0].SettlementRecovery = strings.Repeat("a", MaxOwnerBytes) },
	} {
		t.Run(name, func(t *testing.T) {
			r := owners()
			modify(r)
			if _, err := NewSnapshot(r); err != ErrSnapshot {
				t.Fatal("invalid source accepted")
			}
		})
	}
	for _, input := range []any{
		[]*fixtureOwner{}, []struct {
			RequestID, State string
			Details          []byte
		}{},
		[]struct {
			RequestID, State string
			Details          map[string]int
		}{},
		[]struct {
			RequestID, State string
			Amount           float64
		}{},
		[]struct{ RequestID, State, hidden string }{},
		[]struct{ fixtureOwner }{}, make([]fixtureOwner, MaxSnapshotRows+1),
	} {
		if _, err := NewSnapshot(input); err != ErrSnapshot {
			t.Fatal("unsupported source shape accepted")
		}
	}
	large := make([]fixtureOwner, 132)
	for i := range large {
		large[i] = fixtureOwner{RequestID: fmt.Sprintf("synthetic-%04d", i), State: "settled", SettlementRecovery: strings.Repeat("x", 64000)}
	}
	if _, err := NewSnapshot(large); err != ErrSnapshot {
		t.Fatal("snapshot payload budget not enforced")
	}
}

func TestRedactionAndHiddenFields(t *testing.T) {
	s := mustSnapshot(t, owners())
	p := pages(t, s, 1)[1]
	for _, value := range []any{s, *s, p, &p} {
		for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
			got := fmt.Sprintf(format, value)
			if !strings.Contains(got, "redacted") || strings.Contains(got, "synthetic-") || strings.Contains(got, "private-") {
				t.Fatal("format exposed owner material")
			}
		}
	}
	if bytes, err := s.MarshalJSON(); bytes != nil || err != ErrExport {
		t.Fatal("snapshot serialization must be forbidden")
	}
	if bytes, err := p.MarshalJSON(); bytes != nil || err != ErrExport {
		t.Fatal("page serialization must be forbidden")
	}
	for _, field := range []string{"TokenFingerprint", "SettlementRecovery"} {
		r := owners()
		reflect.ValueOf(&r[1]).Elem().FieldByName(field).SetString("changed")
		if mustSnapshot(t, r).Start() == s.Start() {
			t.Fatalf("json-hidden field %s is not covered", field)
		}
	}
}

// Read the production owner declaration as syntax, without importing model or
// triggering its database TestMain. Every current/future supported scalar must
// affect the canonical snapshot; non-scalars require an explicit redesign.
func TestActualBillingOwnerSchemaEveryScalarAffectsSnapshot(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "..", "model", "billing_finalization.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var declaration *ast.StructType
	ast.Inspect(file, func(node ast.Node) bool {
		if spec, ok := node.(*ast.TypeSpec); ok && spec.Name.Name == "BillingFinalization" {
			declaration, _ = spec.Type.(*ast.StructType)
		}
		return true
	})
	if declaration == nil {
		t.Fatal("owner declaration missing")
	}
	kinds := map[string]reflect.Type{"string": reflect.TypeFor[string](), "int": reflect.TypeFor[int](), "int64": reflect.TypeFor[int64]()}
	var fields []reflect.StructField
	for _, field := range declaration.Fields.List {
		name, ok := field.Type.(*ast.Ident)
		if !ok || kinds[name.Name] == nil || len(field.Names) != 1 {
			t.Fatal("owner schema changed; review exact-copy compatibility explicitly")
		}
		var tag string
		if field.Tag != nil {
			tag, err = strconv.Unquote(field.Tag.Value)
			if err != nil {
				t.Fatal(err)
			}
		}
		fields = append(fields, reflect.StructField{Name: field.Names[0].Name, Type: kinds[name.Name], Tag: reflect.StructTag(tag)})
	}
	typeOf := reflect.StructOf(fields)
	rows := reflect.MakeSlice(reflect.SliceOf(typeOf), 1, 1)
	rows.Index(0).FieldByName("RequestID").SetString("synthetic-owner")
	rows.Index(0).FieldByName("State").SetString("settled")
	start := mustSnapshot(t, rows.Interface()).Start()
	for i, field := range fields {
		copyRows := reflect.MakeSlice(rows.Type(), 1, 1)
		copyRows.Index(0).Set(rows.Index(0))
		value := copyRows.Index(0).Field(i)
		if value.Kind() == reflect.String {
			value.SetString(value.String() + "x")
		} else {
			value.SetInt(1)
		}
		if got := mustSnapshot(t, copyRows.Interface()).Start(); got == start {
			t.Fatalf("owner field %s omitted from snapshot", field.Name)
		}
	}
}
