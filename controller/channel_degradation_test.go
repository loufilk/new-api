package controller

import (
	"context"
	"errors"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelDegradation(t *testing.T) {
	a := qualityKey{1, "a", "m"}
	b := qualityKey{1, "b", "m"}
	c := qualityKey{2, "b", "m"}
	rows := map[qualityKey]*qualityRow{
		a:                 {Samples: 20, P50: 65, Seconds: 9},
		b:                 {Samples: 20, P50: 100, Seconds: 10},
		c:                 {Samples: 19, P50: 100, Seconds: 10},
		{3, "a", "other"}: {Samples: 20, P50: 100},
	}
	classifyQuality(rows, nil)
	assert.Equal(t, "insufficient", rows[a].State)
	assert.Equal(t, "insufficient", rows[c].State)
	delete(rows, b)
	rows[c].Samples = 20
	classifyQuality(rows, nil)
	assert.Equal(t, "observing", rows[a].State)
	assert.Equal(t, "yellow", rows[a].Severity)
	assert.Equal(t, 35., rows[a].Drop)
	assert.Equal(t, "normal", rows[c].State)
	rows[a].Seconds = 8
	classifyQuality(rows, nil)
	assert.Equal(t, "red", rows[a].Severity)
	rows[b] = &qualityRow{Samples: 20, P50: 200, Seconds: 12}
	classifyQuality(rows, nil)
	assert.Equal(t, 150., rows[a].Baseline)
	assert.Equal(t, 10., rows[a].BaseSeconds)
}

func TestChannelDegradationRounds(t *testing.T) {
	a := qualityKey{1, "a", "m"}
	b := qualityKey{2, "a", "m"}
	var prev map[qualityKey]*qualityRow
	for _, step := range []struct {
		out             float64
		state, severity string
	}{
		{50, "observing", "red"}, {50, "confirmed", "red"}, {80, "held", "red"}, {81, "normal", "none"}, {80, "normal", "none"}, {65, "observing", "yellow"},
	} {
		rows := map[qualityKey]*qualityRow{a: {Samples: 20, P50: step.out}, b: {Samples: 20, P50: 100}}
		classifyQuality(rows, prev)
		assert.Equal(t, step.state, rows[a].State)
		assert.Equal(t, step.severity, rows[a].Severity)
		prev = rows
	}
	var cache qualityCache
	calls := 0
	read := func(_ context.Context, start, end int64, visit func(model.QualitySample) error) error {
		calls++
		if calls > 1 {
			return errors.New("private")
		}
		return visit(model.QualitySample{ChannelID: 1, Model: "m", CreatedAt: end - 1, Output: 1, Seconds: 2})
	}
	for range 2 {
		report, err := cache.get(t.Context(), 18000, read)
		require.NoError(t, err)
		require.Len(t, report.Rows, 1)
		assert.Equal(t, "insufficient", report.Rows[0].State)
	}
	assert.Equal(t, 1, calls)
	report, err := cache.get(t.Context(), 18900, read)
	require.Error(t, err)
	assert.Nil(t, report)
	assert.Equal(t, int64(18000), cache.last.End)
}

func TestChannelDegradationMismatch(t *testing.T) {
	for _, test := range []struct {
		decl string
		want int
	}{
		{`{"requested_model":"alias","upstream_model":"gpt-5","returned_model":"provider/gpt-5-2026-01-01"}`, 0},
		{`{"requested_model":"alias","upstream_model":"gpt-5","returned_model":"gpt-5-mini"}`, 1},
		{`{"requested_model":"alias","upstream_model":"gpt-5","returned_model":"gpt-50"}`, 1},
		{`{"requested_model":"alias","upstream_model":"gpt-5","returned_model":"gpt-5-2026-99-99"}`, 1},
		{`{"requested_model":"alias","upstream_model":"gpt-5","returned_model":"provider/alias"}`, 0},
		{`{"requested_model":"alias","upstream_model":"gpt-5","returned_model":"provider/gpt-5"}`, 0},
		{`{"requested_model":"alias","upstream_model":"gpt-5","returned_model":"gpt-5-2026"}`, 0},
		{`{"requested_model":"alias","returned_model":"other"}`, 0},
		{`{"requested_model":"alias","upstream_model":"gpt-5","returned_model":"other"}`, 1},
	} {
		var cache qualityCache
		report, err := cache.get(t.Context(), 18000, func(_ context.Context, start, end int64, visit func(model.QualitySample) error) error {
			return visit(model.QualitySample{ChannelID: 1, Model: "alias", CreatedAt: end - 1, Declaration: test.decl})
		})
		require.NoError(t, err)
		require.Len(t, report.Rows, 1)
		r := report.Rows[0]
		assert.Equal(t, test.want, r.Mismatches)
		payload, err := common.Marshal(report)
		require.NoError(t, err)
		assert.NotContains(t, string(payload), "returned_model")
		assert.NotContains(t, string(payload), "gpt-5")
		assert.Contains(t, string(payload), `"channel_id":1`)
		if test.want > 0 {
			assert.Equal(t, "red", r.Severity)
			assert.Equal(t, "mismatch", r.State)
		} else {
			assert.Equal(t, "insufficient", r.State)
		}
	}
}

func TestChannelDegradationSnapshots(t *testing.T) {
	var cache qualityCache
	report, err := cache.get(t.Context(), 18000, func(_ context.Context, start, end int64, visit func(model.QualitySample) error) error {
		for i := range 20 {
			for _, sample := range []model.QualitySample{
				{ChannelID: 1, Model: "m", CreatedAt: end - 901, Output: 64 + i%2, Seconds: 9},
				{ChannelID: 2, Model: "m", CreatedAt: end - 901, Output: 100, Seconds: 10},
				{ChannelID: 3, Model: "m", CreatedAt: end - 1, Output: 1, Seconds: 0},
			} {
				if err := visit(sample); err != nil {
					return err
				}
			}
		}
		return nil
	})
	require.NoError(t, err)
	require.Len(t, report.Rows, 3)
	assert.Equal(t, int64(3600), report.Start)
	assert.Equal(t, "confirmed", report.Rows[0].State)
	assert.Equal(t, 64.5, report.Rows[0].P50)
	assert.Equal(t, 35.5, report.Rows[0].Drop)
	assert.Equal(t, 20, report.Rows[0].Samples)
}

func TestChannelDegradationOverlappingSignals(t *testing.T) {
	for _, ends := range [][]int64{{18000}, {16200, 17100, 18000}} {
		var cache qualityCache
		for _, end := range ends {
			report, err := cache.get(t.Context(), end, func(_ context.Context, _, _ int64, visit func(model.QualitySample) error) error {
				for range 20 {
					for _, s := range []model.QualitySample{
						{ChannelID: 1, Model: "m", CreatedAt: 3500, Output: 60, Seconds: 10},
						{ChannelID: 1, Model: "m", CreatedAt: 17999, Output: 75, Seconds: 10},
						{ChannelID: 2, Model: "m", CreatedAt: 15000, Output: 100, Seconds: 10},
					} {
						require.NoError(t, visit(s))
					}
				}
				return visit(model.QualitySample{ChannelID: 1, Model: "m", CreatedAt: 3500, Declaration: `{"requested_model":"m","upstream_model":"m","returned_model":"x"}`})
			})
			require.NoError(t, err)
			require.Len(t, report.Rows, 2)
			r := report.Rows[0]
			if end == 18000 {
				assert.Equal(t, "held", r.State)
				assert.Equal(t, "yellow", r.Severity)
				assert.Equal(t, 25., r.Drop)
			} else {
				assert.Equal(t, "mismatch", r.State)
				assert.Equal(t, "red", r.Severity)
			}
		}
	}
}

func TestChannelDegradationBadDeclaration(t *testing.T) {
	var cache qualityCache
	report, err := cache.get(t.Context(), 18000, func(_ context.Context, _, _ int64, visit func(model.QualitySample) error) error {
		for _, decl := range []string{`{"requested_model":"m","upstream_model":"m","returned_model":"x\u0000"}`, `{"returned_model":4}`, `{"`} {
			if err := visit(model.QualitySample{ChannelID: 1, Model: "m", CreatedAt: 17999, Declaration: decl, Seconds: 1, Output: 1}); err != nil {
				return err
			}
		}
		return nil
	})
	require.NoError(t, err)
	require.Len(t, report.Rows, 1)
	assert.Zero(t, report.Rows[0].Mismatches)
	assert.Equal(t, 3, report.Rows[0].Samples)
	assert.Equal(t, 3, report.Rows[0].InvalidDeclarations)
}

func TestChannelDegradationCancelledWaiter(t *testing.T) {
	var cache qualityCache
	started, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		_, _ = cache.get(t.Context(), 18000, func(context.Context, int64, int64, func(model.QualitySample) error) error {
			close(started)
			<-release
			return nil
		})
	}()
	<-started
	defer func() { close(release); <-finished }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := cache.get(ctx, 18000, nil)
	require.ErrorIs(t, err, context.Canceled)
}
