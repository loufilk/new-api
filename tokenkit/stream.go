package tokenkit

import (
	"math"
	"unicode"
	"unicode/utf8"
)

type streamWordType int

const (
	streamWordNone streamWordType = iota
	streamWordLatin
	streamWordNumber
)

// StreamingEstimate incrementally estimates completion tokens with
// results identical to Estimate on the concatenated text.
// Feed each Responses->Chat usage-text chunk (output text, reasoning with its
// separator, tool arguments then tool name) via WriteString; call Tokens
// once the stream completes. Incomplete trailing UTF-8 bytes are buffered
// until the next chunk so byte-split multi-byte runes count exactly once.
type StreamingEstimate struct {
	multipliers weights
	count       float64
	wordType    streamWordType
	wordRun     int
	pending     [utf8.UTFMax]byte
	pendingLen  int
	hasInput    bool
}

// NewStreamingEstimate creates an incremental estimator for a model.
// Provider selection mirrors Estimate.
func NewStreamingEstimate(model string) *StreamingEstimate {
	return newStreamingEstimate(ModelFamily(model))
}

func newStreamingEstimate(family Family) *StreamingEstimate {
	w, ok := familyWeights[family]
	if !ok {
		w = familyWeights[FamilyUnknown]
	}
	return &StreamingEstimate{multipliers: w}
}

// WriteString feeds one usage-text chunk. Chunks must be supplied in the same
// order the converter would append them to its usage text.
func (s *StreamingEstimate) WriteString(chunk string) {
	if s == nil || chunk == "" {
		return
	}
	if s.pendingLen == 0 && utf8.ValidString(chunk) {
		s.hasInput = true
		s.writeValidString(chunk)
		return
	}
	s.Write([]byte(chunk))
}

// Write feeds raw bytes, buffering an incomplete trailing rune.
func (s *StreamingEstimate) Write(p []byte) {
	if s == nil || len(p) == 0 {
		return
	}
	s.hasInput = true
	if prior := s.pendingLen; prior > 0 {
		// Decode only the rune crossing this boundary. Bytes looked at past
		// its end remain in the input for the loop below.
		end := prior + copy(s.pending[prior:], p)
		offset := 0
		for offset < prior {
			prefix := s.pending[offset:end]
			if !utf8.FullRune(prefix) {
				s.pendingLen = copy(s.pending[:], prefix)
				return
			}
			r, size := utf8.DecodeRune(prefix)
			s.countRune(r)
			offset += size
		}
		s.pendingLen = 0
		p = p[offset-prior:]
	}
	for len(p) > 0 {
		r, size := utf8.DecodeRune(p)
		if r == utf8.RuneError && size == 1 && !utf8.FullRune(p) {
			s.pendingLen = copy(s.pending[:], p)
			return
		}
		s.countRune(r)
		p = p[size:]
	}
}

// Tokens snapshots the incremental count identically to Estimate.
func (s *StreamingEstimate) Tokens() int {
	if s == nil {
		return 0
	}
	snapshot := *s
	// At a snapshot, each byte of an incomplete UTF-8 suffix decodes as RuneError.
	for range snapshot.pendingLen {
		snapshot.countRune(utf8.RuneError)
	}
	if !snapshot.hasInput {
		return 0
	}
	return int(math.Ceil(snapshot.count))
}

func (s *StreamingEstimate) writeValidString(chunk string) {
	for _, r := range chunk {
		s.countRune(r)
	}
}

func (s *StreamingEstimate) countRune(r rune) {
	m := &s.multipliers
	if unicode.IsSpace(r) {
		s.wordType = streamWordNone
		if r == '\n' || r == '\t' {
			s.count += m.Newline
		} else {
			s.count += m.Space
		}
		return
	}
	if r >= utf8.RuneSelf && isCJK(r) {
		s.wordType = streamWordNone
		s.count += m.CJK
		return
	}
	if isEmoji(r) {
		s.wordType = streamWordNone
		s.count += m.Emoji
		return
	}
	if unicode.IsLetter(r) || unicode.IsNumber(r) {
		isNum := unicode.IsNumber(r)
		newType := streamWordLatin
		if isNum {
			newType = streamWordNumber
		}
		if s.wordType != newType {
			s.wordRun = 0
			if newType == streamWordNumber {
				s.count += m.Number
			} else {
				s.count += m.Word
			}
			s.wordType = newType
		}
		s.wordRun++
		// Normal words keep the calibrated one-run weight. Long identifiers,
		// unbroken strings and digit runs are split by real tokenizers.
		if newType == streamWordNumber {
			if s.wordRun > 12 && (s.wordRun-13)%3 == 0 {
				s.count++
			}
		} else if s.wordRun > 24 && (s.wordRun-25)%4 == 0 {
			s.count++
		}
		return
	}
	s.wordType = streamWordNone
	if r >= utf8.RuneSelf && isMathSymbol(r) {
		s.count += m.MathSymbol
	} else if r == '@' {
		s.count += m.AtSign
	} else if isURLDelim(r) {
		s.count += m.URLDelim
	} else {
		s.count += m.Symbol
	}
}
