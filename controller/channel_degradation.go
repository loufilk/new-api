package controller

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
)

const (
	qualityWindow   = 240 * 60
	qualityInterval = 15 * 60
	qualityMinimum  = 20
)

type qualityKey struct {
	ChannelID int    `json:"channel_id"`
	Group     string `json:"group"`
	Model     string `json:"model"`
}

type qualityRow struct {
	qualityKey
	Samples             int     `json:"samples"`
	P50                 float64 `json:"p50"`
	Baseline            float64 `json:"baseline"`
	Drop                float64 `json:"drop"`
	Seconds             float64 `json:"seconds"`
	BaseSeconds         float64 `json:"base_seconds"`
	Mismatches          int     `json:"mismatches"`
	State               string  `json:"state"`
	Severity            string  `json:"severity"`
	StatisticalState    string  `json:"statistical_state"`
	StatisticalSeverity string  `json:"statistical_severity"`
	InvalidDeclarations int     `json:"invalid_declarations"`
	outputs             []int
}

type qualityReport struct {
	Start int64         `json:"start"`
	End   int64         `json:"end"`
	Rows  []*qualityRow `json:"rows"`
}

type qualityCache struct {
	once       sync.Once
	slot       chan struct{}
	last       *qualityReport
	retryAfter time.Time
}

var channelQuality qualityCache

func GetChannelDegradation(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	end := time.Now().Unix()
	report, err := channelQuality.get(c.Request.Context(), end-end%qualityInterval, model.ReadQualitySamples)
	if err != nil {
		common.ApiErrorT(c, "Channel quality query failed")
		return
	}
	common.ApiSuccess(c, report)
}

type qualityReader func(context.Context, int64, int64, func(model.QualitySample) error) error

// Reconstruct three adjacent snapshots on cold reads so refreshes never count
// as confirmations. Carry held alerts across consecutive cached snapshots.
func (cache *qualityCache) get(ctx context.Context, end int64, read qualityReader) (*qualityReport, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cache.once.Do(func() { cache.slot = make(chan struct{}, 1) })
	select {
	case cache.slot <- struct{}{}:
		defer func() { <-cache.slot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cache.last != nil && cache.last.End >= end {
		return cache.last, nil
	}
	if time.Now().Before(cache.retryAfter) {
		return nil, errors.New("quality query cooling down")
	}

	previous := map[qualityKey]*qualityRow{}
	rounds := 3
	if cache.last != nil && cache.last.End == end-qualityInterval {
		rounds = 1
		for _, r := range cache.last.Rows {
			previous[r.qualityKey] = r
		}
	}
	windows := make([]map[qualityKey]*qualityRow, rounds)
	for i := range windows {
		windows[i] = map[qualityKey]*qualityRow{}
	}
	err := read(ctx, end-qualityWindow-int64(rounds-1)*qualityInterval, end, func(s model.QualitySample) error {
		key := qualityKey{s.ChannelID, s.Group, s.Model}
		mismatch, invalid := qualityMismatch(s.Declaration)
		for i, window := range windows {
			until := end - int64(i)*qualityInterval
			if s.CreatedAt < until-qualityWindow || s.CreatedAt >= until {
				continue
			}
			r := window[key]
			if r == nil {
				if len(window) >= 5000 || len(s.Model) > 512 || len(s.Group) > 512 {
					return errors.New("quality dimension limit exceeded")
				}
				r = &qualityRow{qualityKey: key}
				window[key] = r
			}
			if invalid || s.InvalidDeclaration {
				r.InvalidDeclarations++
			} else if mismatch {
				r.Mismatches++
			}
			if s.Output > 0 && s.Seconds > 0 {
				r.outputs = append(r.outputs, s.Output)
				r.Seconds += float64(s.Seconds)
			}
		}
		return nil
	})
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			cache.retryAfter = time.Now().Add(30 * time.Second)
		}
		return nil, err
	}
	for i := rounds - 1; i >= 0; i-- {
		for _, r := range windows[i] {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			r.Samples = len(r.outputs)
			if r.Samples > 0 {
				slices.Sort(r.outputs)
				r.P50 = (float64(r.outputs[(r.Samples-1)/2]) + float64(r.outputs[r.Samples/2])) / 2
				r.Seconds /= float64(r.Samples)
				r.outputs = nil
			}
		}
		classifyQuality(windows[i], previous)
		previous = windows[i]
	}
	report := &qualityReport{Start: end - qualityWindow, End: end, Rows: make([]*qualityRow, 0, len(previous))}
	for _, r := range previous {
		report.Rows = append(report.Rows, r)
	}
	rank := map[string]int{"red": 2, "yellow": 1}
	slices.SortFunc(report.Rows, func(a, b *qualityRow) int {
		return cmp.Or(
			cmp.Compare(b.Mismatches, a.Mismatches),
			cmp.Compare(rank[b.Severity], rank[a.Severity]),
			cmp.Compare(b.Drop, a.Drop),
			cmp.Compare(a.Model, b.Model),
			cmp.Compare(a.ChannelID, b.ChannelID),
			cmp.Compare(a.Group, b.Group),
		)
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cache.last = report
	return report, nil
}

func classifyQuality(rows, previous map[qualityKey]*qualityRow) {
	type pool struct {
		channels           map[int]bool
		outputs, durations []float64
		baseline, seconds  float64
	}
	pools := map[string]*pool{}
	for key, r := range rows {
		if r.Samples < qualityMinimum {
			continue
		}
		p := pools[key.Model]
		if p == nil {
			p = &pool{channels: map[int]bool{}}
			pools[key.Model] = p
		}
		p.channels[key.ChannelID] = true
		p.outputs = append(p.outputs, r.P50)
		p.durations = append(p.durations, r.Seconds)
		if r.P50 > p.baseline {
			p.baseline, p.seconds = r.P50, r.Seconds
		}
	}
	// Match the main-site probe: max for pairs, interpolated P75 for larger pools.
	for _, p := range pools {
		n := len(p.outputs)
		if n <= 2 {
			continue
		}
		slices.Sort(p.outputs)
		slices.Sort(p.durations)
		pos := float64(n-1) * 0.75
		lo := int(pos)
		p.baseline = p.outputs[lo] + (pos-float64(lo))*(p.outputs[lo+1]-p.outputs[lo])
		p.seconds = (p.durations[(n-1)/2] + p.durations[n/2]) / 2
	}
	for key, r := range rows {
		r.State, r.Severity = "insufficient", "none"
		p := pools[key.Model]
		if r.Samples >= qualityMinimum && p != nil && len(p.channels) >= 2 && p.baseline > 0 {
			r.Baseline, r.BaseSeconds = p.baseline, p.seconds
			r.Drop = 100 * (p.baseline - r.P50) / p.baseline
			r.State = "normal"
			prev := previous[key]
			active := prev != nil && (prev.StatisticalState == "confirmed" || prev.StatisticalState == "held")
			if r.Drop >= 35 {
				r.State, r.Severity = "observing", "yellow"
				if active || prev != nil && prev.StatisticalState == "observing" {
					r.State = "confirmed"
				}
				if r.Drop >= 50 || r.Seconds > 0 && r.Seconds*100 <= 80*p.seconds || active && prev.StatisticalSeverity == "red" {
					r.Severity = "red"
				}
			} else if active && r.Drop >= 20 {
				r.State, r.Severity = "held", prev.StatisticalSeverity
			}
		}
		r.StatisticalState, r.StatisticalSeverity = r.State, r.Severity
		if r.Mismatches > 0 {
			r.State, r.Severity = "mismatch", "red"
		}
	}
}

// Match the recorded request alias or actual mapped target. Allow a provider
// namespace on bare names and a release date, never arbitrary variant suffixes.
func qualityMismatch(raw string) (mismatch, invalid bool) {
	if raw == "" {
		return false, false
	}
	var decl relaycommon.ResponseModel
	if common.UnmarshalJsonStr(raw, &decl) != nil {
		return false, true
	}
	for _, name := range []string{decl.RequestedModel, decl.UpstreamModel, decl.ReturnedModel} {
		if strings.TrimSpace(name) == "" || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return false, true
		}
	}
	returned := strings.TrimSpace(decl.ReturnedModel)
	for _, expected := range []string{decl.RequestedModel, decl.UpstreamModel} {
		expected = strings.TrimSpace(expected)
		actual := returned
		if !strings.Contains(expected, "/") {
			actual = actual[strings.LastIndexByte(actual, '/')+1:]
		}
		if strings.EqualFold(actual, expected) {
			return false, false
		}
		if len(actual) <= len(expected) || !strings.EqualFold(actual[:len(expected)], expected) || actual[len(expected)] != '-' {
			continue
		}
		suffix := actual[len(expected)+1:]
		for _, layout := range []string{"2006", "2006-01-02", "20060102"} {
			if _, err := time.Parse(layout, suffix); err == nil {
				return false, false
			}
		}
	}
	return true, false
}
