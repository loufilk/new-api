// Package billingshadow is a dormant, memory-only terminal-owner inventory.
// It neither reads a database nor certifies a row for archival/deletion. A
// caller must supply an already frozen, complete, finite synthetic snapshot.
package billingshadow

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"reflect"
	"strings"
	"unicode/utf8"
)

const (
	MaxSnapshotRows  = 4096
	MaxPageRows      = 128
	MaxOwnerBytes    = 64 << 10
	MaxSnapshotBytes = 8 << 20
	maxOwnerFields   = 128
)

var (
	ErrSnapshot = errors.New("invalid or oversized billing shadow snapshot")
	ErrCursor   = errors.New("billing shadow cursor does not match the frozen snapshot")
	ErrPage     = errors.New("billing shadow page differs from its frozen source")
	ErrCoverage = errors.New("billing shadow traversal has missing, repeated, or reordered pages")
	ErrExport   = errors.New("billing shadow owner data is memory-only and cannot be serialized")
)

// Cursor is an opaque restart checkpoint, not a financial authorization. It
// contains no owner IDs, credentials, fingerprints, or recovery arguments.
// Resume is possible only after recreating the exact same frozen snapshot.
type Cursor struct {
	Snapshot string `json:"snapshot"`
	Prefix   string `json:"prefix"`
	Offset   int    `json:"offset"`
}

// Counts are inventory counts only. Settled/Refunded candidates still require
// authoritative ledger, original Key, subscription and dependency verification
// before any future archive eligibility decision. This package cannot do that.
type Counts struct {
	Scanned     int
	Settled     int
	Refunded    int
	Nonterminal int
}

type owner struct {
	value reflect.Value // detached scalar struct; never exposed or serialized
	id    string
	state string
	sum   [sha256.Size]byte
}

// Snapshot retains EVERY source owner, including nonterminal IDs, in private
// memory. There is deliberately no DB adapter, file export or raw-row getter.
type Snapshot struct {
	rows     []owner
	prefixes [][sha256.Size]byte
	sum      [sha256.Size]byte
}

// Page retains exact copies of terminal candidates in private memory. Skipped
// nonterminal IDs still participate in the cursor and full traversal proof.
type Page struct {
	before Cursor
	after  Cursor
	counts Counts
	copies []owner
}

// NewSnapshot accepts a finite slice of same-type scalar structs ordered by
// bytewise RequestID (equivalent to a future explicit PostgreSQL C collation).
// It does not sort or deduplicate: either would hide bad/missing input coverage.
// Struct field tags are intentionally ignored, including json:"-": otherwise
// original token fingerprints and recovery evidence would silently disappear.
// Unsupported new field types fail closed rather than produce partial copies.
func NewSnapshot(values any) (*Snapshot, error) {
	v := reflect.ValueOf(values)
	if !v.IsValid() || v.Kind() != reflect.Slice || v.IsNil() || v.Len() > MaxSnapshotRows {
		return nil, ErrSnapshot
	}
	t := v.Type().Elem()
	if t.Kind() != reflect.Struct || t.NumField() == 0 || t.NumField() > maxOwnerFields {
		return nil, ErrSnapshot
	}
	idIndex, stateIndex := -1, -1
	schema := sha256.New()
	frame(schema, "billing-owner-shadow-schema-v1")
	frame(schema, t.PkgPath())
	frame(schema, t.Name())
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if field.PkgPath != "" || field.Anonymous || len(field.Name) > 128 || !scalar(field.Type.Kind()) {
			return nil, ErrSnapshot
		}
		frame(schema, field.Name)
		frame(schema, field.Type.Kind().String())
		frame(schema, field.Type.PkgPath())
		frame(schema, field.Type.String())
		if field.Name == "RequestID" && field.Type.Kind() == reflect.String {
			idIndex = i
		}
		if field.Name == "State" && field.Type.Kind() == reflect.String {
			stateIndex = i
		}
	}
	if idIndex < 0 || stateIndex < 0 {
		return nil, ErrSnapshot
	}
	schemaSum := schema.Sum(nil)
	s := &Snapshot{rows: make([]owner, 0, v.Len()), prefixes: make([][sha256.Size]byte, v.Len()+1)}
	chain := sha256.New()
	frame(chain, "billing-owner-shadow-prefix-v1")
	_, _ = chain.Write(schemaSum)
	copy(s.prefixes[0][:], chain.Sum(nil))
	totalBytes := 0
	for i := 0; i < v.Len(); i++ {
		// All allowed fields are scalar; Set detaches the struct from the source
		// slice. Strings are immutable. No pointers, maps or slices are admitted.
		copyValue := reflect.New(t).Elem()
		copyValue.Set(v.Index(i))
		row := owner{value: copyValue, id: copyValue.Field(idIndex).String(), state: copyValue.Field(stateIndex).String()}
		if row.id == "" || len(row.id) > 64 || strings.TrimSpace(row.id) != row.id ||
			!utf8.ValidString(row.id) || strings.ContainsRune(row.id, '\x00') ||
			(i > 0 && s.rows[i-1].id >= row.id) || row.state == "" || len(row.state) > 24 {
			return nil, ErrSnapshot
		}
		h := sha256.New()
		frame(h, "billing-owner-shadow-record-v1")
		_, _ = h.Write(schemaSum)
		ownerBytes := 0
		for j := 0; j < t.NumField(); j++ {
			field := copyValue.Field(j)
			size := 8
			if field.Kind() == reflect.String {
				size = len(field.String())
			}
			if size > MaxOwnerBytes-ownerBytes || size > MaxSnapshotBytes-totalBytes {
				return nil, ErrSnapshot
			}
			ownerBytes += size
			totalBytes += size
			writeScalar(h, field)
			if field.Kind() == reflect.String {
				// Detach even a short substring of a very large backing string.
				// The retained memory budget must not pin the caller's buffer.
				field.SetString(strings.Clone(field.String()))
			}
		}
		row.id = copyValue.Field(idIndex).String()
		row.state = copyValue.Field(stateIndex).String()
		copy(row.sum[:], h.Sum(nil))
		s.rows = append(s.rows, row)
		next := sha256.New()
		frame(next, "billing-owner-shadow-prefix-step-v1")
		_, _ = next.Write(s.prefixes[i][:])
		_, _ = next.Write(row.sum[:])
		copy(s.prefixes[i+1][:], next.Sum(nil))
	}
	manifest := sha256.New()
	frame(manifest, "billing-owner-shadow-manifest-v1")
	_, _ = manifest.Write(schemaSum)
	var count [8]byte
	binary.BigEndian.PutUint64(count[:], uint64(len(s.rows)))
	_, _ = manifest.Write(count[:])
	_, _ = manifest.Write(s.prefixes[len(s.rows)][:])
	copy(s.sum[:], manifest.Sum(nil))
	return s, nil
}

func scalar(k reflect.Kind) bool {
	switch k {
	case reflect.String, reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	default:
		return false
	}
}

func frame(h hash.Hash, value string) {
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(value)))
	_, _ = h.Write(length[:])
	_, _ = io.WriteString(h, value)
}

func writeScalar(h hash.Hash, v reflect.Value) {
	if v.Kind() == reflect.String {
		frame(h, v.String())
		return
	}
	var value uint64
	switch v.Kind() {
	case reflect.Bool:
		if v.Bool() {
			value = 1
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		value = uint64(v.Int())
	default:
		value = v.Uint()
	}
	var raw [8]byte
	binary.BigEndian.PutUint64(raw[:], value)
	_, _ = h.Write(raw[:])
}

func (s *Snapshot) cursor(offset int) Cursor {
	return Cursor{Snapshot: hex.EncodeToString(s.sum[:]), Prefix: hex.EncodeToString(s.prefixes[offset][:]), Offset: offset}
}

func (s *Snapshot) Start() Cursor {
	if s == nil || len(s.prefixes) != len(s.rows)+1 {
		return Cursor{}
	}
	return s.cursor(0)
}

func (s *Snapshot) validCursor(c Cursor) bool {
	return s != nil && len(s.prefixes) == len(s.rows)+1 && c.Offset >= 0 && c.Offset <= len(s.rows) && c == s.cursor(c.Offset)
}

// CopyPage has no I/O or financial side effects. A page advances over ALL input
// IDs, even when it has zero terminal candidates. Empty copies is not EOF.
func (s *Snapshot) CopyPage(c Cursor, limit int) (Page, error) {
	if !s.validCursor(c) {
		return Page{}, ErrCursor
	}
	if limit < 1 || limit > MaxPageRows {
		return Page{}, ErrPage
	}
	end := min(len(s.rows), c.Offset+limit)
	p := Page{before: c, after: s.cursor(end), counts: Counts{Scanned: end - c.Offset}}
	for _, row := range s.rows[c.Offset:end] {
		switch row.state {
		case "settled":
			p.counts.Settled++
			p.copies = append(p.copies, cloneOwner(row))
		case "refunded":
			p.counts.Refunded++
			p.copies = append(p.copies, cloneOwner(row))
		default:
			p.counts.Nonterminal++
		}
	}
	return p, nil
}

func cloneOwner(row owner) owner {
	copyValue := reflect.New(row.value.Type()).Elem()
	copyValue.Set(row.value)
	row.value = copyValue
	return row
}

func (p Page) Next() Cursor   { return p.after }
func (p Page) Counts() Counts { return p.counts }

func (s *Snapshot) Done(c Cursor) bool { return s.validCursor(c) && c.Offset == len(s.rows) }

// VerifyPage checks exact in-memory owner equality, not only aggregate money or
// hashes. It proves a copy of this input snapshot, NOT a valid original charge.
func (s *Snapshot) VerifyPage(p Page) error {
	if !s.validCursor(p.before) || !s.validCursor(p.after) || p.counts.Scanned < 0 || p.counts.Scanned > MaxPageRows ||
		p.after.Offset-p.before.Offset != p.counts.Scanned || (p.counts.Scanned == 0 && !s.Done(p.before)) {
		return ErrPage
	}
	expected, err := s.CopyPage(p.before, max(1, p.counts.Scanned))
	if err != nil || expected.after != p.after || expected.counts != p.counts || len(expected.copies) != len(p.copies) {
		return ErrPage
	}
	for i, a := range expected.copies {
		b := p.copies[i]
		if a.id != b.id || a.state != b.state || a.sum != b.sum || !b.value.IsValid() || !b.value.CanInterface() ||
			!reflect.DeepEqual(a.value.Interface(), b.value.Interface()) {
			return ErrPage
		}
	}
	return nil
}

// VerifyTraversal requires complete, contiguous coverage starting from zero.
// A lone valid last page cannot certify coverage, nor can an empty-candidate
// page end a scan. Reconstructed snapshots reject cursors if ANY old ID changed.
func (s *Snapshot) VerifyTraversal(pages []Page) error {
	if s == nil || len(pages) == 0 || len(pages) > MaxSnapshotRows+1 {
		return ErrCoverage
	}
	c := s.Start()
	for i, p := range pages {
		if p.before != c || (i > 0 && s.Done(c)) || s.VerifyPage(p) != nil {
			return ErrCoverage
		}
		c = p.after
	}
	if !s.Done(c) {
		return ErrCoverage
	}
	return nil
}

// Formatting is deliberately opaque even with %#v/%+v. This is not an API DTO
// or an export format; adding a durable destination requires a separate design.
func (Snapshot) String() string   { return "<billing-shadow-snapshot:redacted>" }
func (Snapshot) GoString() string { return "<billing-shadow-snapshot:redacted>" }
func (Snapshot) Format(w fmt.State, _ rune) {
	_, _ = io.WriteString(w, "<billing-shadow-snapshot:redacted>")
}
func (Snapshot) MarshalJSON() ([]byte, error) { return nil, ErrExport }
func (Page) String() string                   { return "<billing-shadow-page:redacted>" }
func (Page) GoString() string                 { return "<billing-shadow-page:redacted>" }
func (Page) Format(w fmt.State, _ rune)       { _, _ = io.WriteString(w, "<billing-shadow-page:redacted>") }
func (Page) MarshalJSON() ([]byte, error)     { return nil, ErrExport }
