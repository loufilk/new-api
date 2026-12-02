package helper

import (
	"bufio"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// One small upstream read at a time exercises scanner growth without relying on
// the way net/http groups chunks from a live connection.
type fragmentedStreamReader struct {
	reader    io.Reader
	max       int
	maxBuffer int
}

func (r *fragmentedStreamReader) Read(p []byte) (int, error) {
	r.maxBuffer = max(r.maxBuffer, len(p))
	return r.reader.Read(p[:min(len(p), r.max)])
}

func TestNewStreamScannerSmallEventBuffer(t *testing.T) {
	reader := &fragmentedStreamReader{
		reader: strings.NewReader("data: small delta\n\n"),
		max:    31,
	}
	scanner := NewStreamScanner(reader)
	require.True(t, scanner.Scan())
	assert.Equal(t, "data: small delta", scanner.Text())
	for scanner.Scan() {
	}
	require.NoError(t, scanner.Err())
	assert.LessOrEqual(t, reader.maxBuffer, 4<<10, "small events must not allocate the old 64 KiB per active stream")
}

func TestNewStreamScannerBufferGrowthPreservesLines(t *testing.T) {
	for _, size := range []int{4095, 4096, 4097, 65535, 65536, 65537, 128 << 10} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			first := "data: " + strings.Repeat("x", size)
			last := "data: {\"usage\":{\"total_tokens\":42}}"
			scanner := NewStreamScanner(&fragmentedStreamReader{
				reader: strings.NewReader(first + "\r\n\ndata: [DONE]\n" + last),
				max:    31,
			})
			var got []string
			for scanner.Scan() {
				got = append(got, scanner.Text())
			}
			require.NoError(t, scanner.Err())
			assert.Equal(t, []string{first, "", "data: [DONE]", last}, got)
		})
	}
}

func TestNewStreamScannerGrowthKeepsCallerLimit(t *testing.T) {
	// Cover limits both below and above the starting capacity. Growing must not
	// weaken the task/plugin caller's ceiling, including the line terminator.
	for _, limit := range []int{1024, 4096, 8192, 65536} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			valid := strings.Repeat("x", limit-1)
			scanner := NewStreamScanner(strings.NewReader(valid+"\n"), limit)
			require.True(t, scanner.Scan())
			assert.Equal(t, valid, scanner.Text())
			assert.False(t, scanner.Scan())
			require.NoError(t, scanner.Err())
			scanner = NewStreamScanner(strings.NewReader(strings.Repeat("x", limit)+"\n"), limit)
			assert.False(t, scanner.Scan())
			require.ErrorIs(t, scanner.Err(), bufio.ErrTooLong)
		})
	}
}

// Baseline64KiB deliberately keeps the old allocation behavior in the same
// binary so memory/time comparisons use identical fixtures and Go/runtime.
// This microbenchmark measures parsing/allocation, not network TTFT or RPM.
func BenchmarkStreamScannerBuffer(b *testing.B) {
	for _, fixture := range []struct {
		name string
		body string
	}{
		{"TextDeltas", strings.Repeat("data: "+strings.Repeat("x", 240)+"\n\n", 64)},
		{"LargeEvent128KiB", "data: " + strings.Repeat("x", 128<<10) + "\n\n"},
	} {
		for _, factory := range []struct {
			name string
			new  func(io.Reader) *bufio.Scanner
		}{
			{"Current", func(r io.Reader) *bufio.Scanner { return NewStreamScanner(r) }},
			{"Baseline64KiB", func(r io.Reader) *bufio.Scanner {
				scanner := bufio.NewScanner(r)
				limit := getScannerBufferSize()
				scanner.Buffer(make([]byte, min(64<<10, limit)), limit)
				return scanner
			}},
		} {
			b.Run(fixture.name+"/"+factory.name, func(b *testing.B) {
				b.ReportAllocs()
				b.SetBytes(int64(len(fixture.body)))
				for b.Loop() {
					scanner := factory.new(strings.NewReader(fixture.body))
					for scanner.Scan() {
						_ = scanner.Bytes()
					}
					if err := scanner.Err(); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
