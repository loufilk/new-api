package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func resetTokenRoutingMetricState(t *testing.T, capLimit int) {
	t.Helper()
	prevCap := tokenRoutingMetricKeyCap
	tokenRoutingMetricAggregates.Lock()
	tokenRoutingMetricAggregates.rows = make(map[tokenRoutingMetricKey]tokenRoutingMetricAggregate)
	tokenRoutingMetricAggregates.dropped = 0
	tokenRoutingMetricKeyCap = capLimit
	tokenRoutingMetricAggregates.Unlock()
	t.Cleanup(func() {
		tokenRoutingMetricAggregates.Lock()
		tokenRoutingMetricAggregates.rows = make(map[tokenRoutingMetricKey]tokenRoutingMetricAggregate)
		tokenRoutingMetricAggregates.dropped = 0
		tokenRoutingMetricKeyCap = prevCap
		tokenRoutingMetricAggregates.Unlock()
	})
}

func TestTokenRoutingMetricCapExistingAggregatesAndNewDropped(t *testing.T) {
	resetTokenRoutingMetricState(t, 2)

	recordTokenRoutingObservation(1, "model-a", "group-a", true, 10*time.Millisecond)
	recordTokenRoutingObservation(1, "model-b", "group-a", false, 50*time.Millisecond)
	// Existing key still aggregates when map is at cap.
	recordTokenRoutingObservation(1, "model-a", "group-a", true, 25*time.Millisecond)
	// New key beyond cap is dropped and counted.
	recordTokenRoutingObservation(1, "model-c", "group-a", true, 30*time.Millisecond)
	recordTokenRoutingObservation(1, "model-d", "group-a", false, 40*time.Millisecond)

	tokenRoutingMetricAggregates.Lock()
	defer tokenRoutingMetricAggregates.Unlock()
	require.Len(t, tokenRoutingMetricAggregates.rows, 2)
	assert.EqualValues(t, 2, tokenRoutingMetricAggregates.dropped)

	var foundA, foundB bool
	for key, row := range tokenRoutingMetricAggregates.rows {
		switch key.model {
		case "model-a":
			foundA = true
			assert.EqualValues(t, 2, row.requestCount)
			assert.EqualValues(t, 2, row.successCount)
			assert.EqualValues(t, 35, row.totalLatencyMs)
		case "model-b":
			foundB = true
			assert.EqualValues(t, 1, row.requestCount)
			assert.EqualValues(t, 0, row.successCount)
			assert.EqualValues(t, 0, row.totalLatencyMs)
		default:
			t.Fatalf("unexpected key %q retained above cap", key.model)
		}
	}
	assert.True(t, foundA)
	assert.True(t, foundB)
}

func TestTokenRoutingMetricCapFailedRowsMergeBackUpToCap(t *testing.T) {
	resetTokenRoutingMetricState(t, 3)
	prevDB := model.DB
	model.DB = nil
	t.Cleanup(func() {
		model.DB = prevDB
	})

	recordTokenRoutingObservation(1, "model-a", "group-a", true, 10*time.Millisecond)
	recordTokenRoutingObservation(1, "model-b", "group-a", true, 20*time.Millisecond)
	recordTokenRoutingObservation(1, "model-c", "group-a", true, 30*time.Millisecond)

	// Lower cap before failed flush merges rows back so only 2 of the 3 failed
	// keys can be retained and the 3rd is dropped under the cap rule.
	tokenRoutingMetricAggregates.Lock()
	tokenRoutingMetricKeyCap = 2
	tokenRoutingMetricAggregates.Unlock()

	err := FlushTokenRoutingMetrics(context.Background())
	require.Error(t, err)

	tokenRoutingMetricAggregates.Lock()
	defer tokenRoutingMetricAggregates.Unlock()
	assert.Len(t, tokenRoutingMetricAggregates.rows, 2)
	assert.Zero(t, tokenRoutingMetricAggregates.dropped, "dropped counter resets on flush")
}

func TestTokenRoutingMetricSkipsOverlongModelAndGroup(t *testing.T) {
	resetTokenRoutingMetricState(t, 16)

	overlongModel := strings.Repeat("m", model.TokenRoutingMetricMaxModelNameLen+1)
	overlongGroup := strings.Repeat("g", model.TokenRoutingMetricMaxGroupLen+1)
	recordTokenRoutingObservation(1, overlongModel, "group-a", true, 10*time.Millisecond)
	recordTokenRoutingObservation(1, "model-a", overlongGroup, true, 10*time.Millisecond)

	// Multibyte model name with exactly 128 runes (>128 bytes) is valid.
	validMultibyteModel := strings.Repeat("中", model.TokenRoutingMetricMaxModelNameLen)
	recordTokenRoutingObservation(1, validMultibyteModel, "group-a", true, 15*time.Millisecond)

	tokenRoutingMetricAggregates.Lock()
	defer tokenRoutingMetricAggregates.Unlock()
	require.Len(t, tokenRoutingMetricAggregates.rows, 1)
	assert.Zero(t, tokenRoutingMetricAggregates.dropped)
	for key := range tokenRoutingMetricAggregates.rows {
		assert.Equal(t, validMultibyteModel, key.model)
	}
}

func TestTokenRoutingMetricFailedOldBucketDroppedAndRecentRetained(t *testing.T) {
	resetTokenRoutingMetricState(t, 16)
	prevDB := model.DB
	model.DB = nil
	t.Cleanup(func() {
		model.DB = prevDB
	})

	now := time.Now().Unix()
	currentBucket := now - now%tokenRoutingMetricBucket
	oldKey := tokenRoutingMetricKey{channelID: 1, model: "old-model", group: "group-a", bucket: currentBucket - 3*tokenRoutingMetricBucket}
	recentKey := tokenRoutingMetricKey{channelID: 1, model: "recent-model", group: "group-a", bucket: currentBucket - tokenRoutingMetricBucket}

	tokenRoutingMetricAggregates.Lock()
	tokenRoutingMetricAggregates.rows[oldKey] = tokenRoutingMetricAggregate{requestCount: 4, successCount: 2, totalLatencyMs: 80}
	tokenRoutingMetricAggregates.rows[recentKey] = tokenRoutingMetricAggregate{requestCount: 2, successCount: 2, totalLatencyMs: 40}
	tokenRoutingMetricAggregates.Unlock()

	require.Error(t, FlushTokenRoutingMetrics(context.Background()))

	tokenRoutingMetricAggregates.Lock()
	defer tokenRoutingMetricAggregates.Unlock()
	require.Len(t, tokenRoutingMetricAggregates.rows, 1)
	_, hasOld := tokenRoutingMetricAggregates.rows[oldKey]
	assert.False(t, hasOld, "failed row older than 2 buckets must be dropped")
	retained, hasRecent := tokenRoutingMetricAggregates.rows[recentKey]
	assert.True(t, hasRecent, "recent failed row must be merged back")
	assert.EqualValues(t, 2, retained.requestCount)
}

func TestTokenRoutingMetricStopRuleAfterThreeConsecutiveRowFailures(t *testing.T) {
	resetTokenRoutingMetricState(t, 1024)
	prevDB := model.DB
	prevBatch := recordTokenRoutingMetricsBatch
	prevRow := recordTokenRoutingMetricRow
	model.DB = &gorm.DB{}
	t.Cleanup(func() {
		model.DB = prevDB
		recordTokenRoutingMetricsBatch = prevBatch
		recordTokenRoutingMetricRow = prevRow
	})

	batchCalls := 0
	rowCalls := 0
	dbErr := errors.New("db outage")
	recordTokenRoutingMetricsBatch = func(ctx context.Context, rows []model.TokenRoutingMetric) error {
		batchCalls++
		return dbErr
	}
	recordTokenRoutingMetricRow = func(ctx context.Context, channelID int, modelName, group string, bucketTs, requestCount, successCount, totalLatencyMs int64) error {
		rowCalls++
		return dbErr
	}

	totalKeys := model.TokenRoutingMetricBatchSize + 5
	for i := range totalKeys {
		recordTokenRoutingObservation(1, "model-"+strconv.Itoa(i), "group-a", true, 10*time.Millisecond)
	}

	require.ErrorIs(t, FlushTokenRoutingMetrics(context.Background()), dbErr)
	assert.Equal(t, 1, batchCalls, "second chunk must not be attempted after abort")
	assert.Equal(t, tokenRoutingMetricMaxConsecutiveRowErrorsOutage, rowCalls, "must stop after 3 consecutive single-row failures")

	tokenRoutingMetricAggregates.Lock()
	assert.Len(t, tokenRoutingMetricAggregates.rows, totalKeys, "all failed and untried rows must be merged back")
	tokenRoutingMetricAggregates.Unlock()

	// Cancelled context must not start the row-by-row pass.
	batchCalls = 0
	rowCalls = 0
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, FlushTokenRoutingMetrics(cancelled), context.Canceled)
	assert.Zero(t, batchCalls)
	assert.Zero(t, rowCalls)
}

func TestTokenRoutingMetricSkipsNULAndInvalidUTF8(t *testing.T) {
	resetTokenRoutingMetricState(t, 16)

	recordTokenRoutingObservation(1, "bad\x00model", "group-a", true, 10*time.Millisecond)
	recordTokenRoutingObservation(1, "model-a", "bad\x00group", true, 10*time.Millisecond)
	recordTokenRoutingObservation(1, "bad\xffutf8", "group-a", true, 10*time.Millisecond)
	recordTokenRoutingObservation(1, "model-a", "bad\xfeutf8", true, 10*time.Millisecond)

	tokenRoutingMetricAggregates.Lock()
	defer tokenRoutingMetricAggregates.Unlock()
	assert.Empty(t, tokenRoutingMetricAggregates.rows)
	assert.Zero(t, tokenRoutingMetricAggregates.dropped)
}

func TestTokenRoutingMetricBatchFailureFallbackSemantics(t *testing.T) {
	t.Run("all single rows fail merges back and returns error", func(t *testing.T) {
		resetTokenRoutingMetricState(t, 64)
		prevDB := model.DB
		prevBatch := recordTokenRoutingMetricsBatch
		prevRow := recordTokenRoutingMetricRow
		model.DB = &gorm.DB{}
		t.Cleanup(func() {
			model.DB = prevDB
			recordTokenRoutingMetricsBatch = prevBatch
			recordTokenRoutingMetricRow = prevRow
		})

		dbErr := errors.New("outage")
		recordTokenRoutingMetricsBatch = func(ctx context.Context, rows []model.TokenRoutingMetric) error {
			return dbErr
		}
		recordTokenRoutingMetricRow = func(ctx context.Context, channelID int, modelName, group string, bucketTs, requestCount, successCount, totalLatencyMs int64) error {
			return dbErr
		}

		for i := range 5 {
			recordTokenRoutingObservation(1, "m-"+strconv.Itoa(i), "g", true, 10*time.Millisecond)
		}
		require.ErrorIs(t, FlushTokenRoutingMetrics(context.Background()), dbErr)

		tokenRoutingMetricAggregates.Lock()
		defer tokenRoutingMetricAggregates.Unlock()
		assert.Len(t, tokenRoutingMetricAggregates.rows, 5)
	})

	t.Run("all single rows succeed leaves nothing pending and returns nil", func(t *testing.T) {
		resetTokenRoutingMetricState(t, 64)
		prevDB := model.DB
		prevBatch := recordTokenRoutingMetricsBatch
		prevRow := recordTokenRoutingMetricRow
		model.DB = &gorm.DB{}
		t.Cleanup(func() {
			model.DB = prevDB
			recordTokenRoutingMetricsBatch = prevBatch
			recordTokenRoutingMetricRow = prevRow
		})

		written := 0
		recordTokenRoutingMetricsBatch = func(ctx context.Context, rows []model.TokenRoutingMetric) error {
			return errors.New("batch rejected")
		}
		recordTokenRoutingMetricRow = func(ctx context.Context, channelID int, modelName, group string, bucketTs, requestCount, successCount, totalLatencyMs int64) error {
			written++
			return nil
		}

		for i := range 5 {
			recordTokenRoutingObservation(1, "m-"+strconv.Itoa(i), "g", true, 10*time.Millisecond)
		}
		require.NoError(t, FlushTokenRoutingMetrics(context.Background()))
		assert.Equal(t, 5, written)

		tokenRoutingMetricAggregates.Lock()
		defer tokenRoutingMetricAggregates.Unlock()
		assert.Empty(t, tokenRoutingMetricAggregates.rows)
	})
}

func TestTokenRoutingMetricRefusedAndValidConverge(t *testing.T) {
	resetTokenRoutingMetricState(t, 1024)
	prevDB := model.DB
	prevBatch := recordTokenRoutingMetricsBatch
	prevRow := recordTokenRoutingMetricRow
	model.DB = &gorm.DB{}
	t.Cleanup(func() {
		model.DB = prevDB
		recordTokenRoutingMetricsBatch = prevBatch
		recordTokenRoutingMetricRow = prevRow
	})

	stored := map[string]bool{}
	recordTokenRoutingMetricsBatch = func(ctx context.Context, rows []model.TokenRoutingMetric) error {
		for _, r := range rows {
			if strings.HasSuffix(r.ModelName, "-r") {
				return errors.New("row refused")
			}
		}
		for _, r := range rows {
			stored[r.ModelName] = true
		}
		return nil
	}
	recordTokenRoutingMetricRow = func(ctx context.Context, channelID int, modelName, group string, bucketTs, requestCount, successCount, totalLatencyMs int64) error {
		if strings.HasSuffix(modelName, "-r") {
			return errors.New("row refused")
		}
		stored[modelName] = true
		return nil
	}

	const validCount = 100
	const refusedCount = 100
	for i := range validCount {
		recordTokenRoutingObservation(1, fmt.Sprintf("k-%03d-v", i), "g", true, 10*time.Millisecond)
	}
	for i := range refusedCount {
		recordTokenRoutingObservation(1, fmt.Sprintf("k-%03d-r", i), "g", true, 10*time.Millisecond)
	}

	// In canonical sorted order ("k-000-r" < "k-000-v" < ... < "k-099-v"),
	// every refused run has length 1 (< 3 before first success, < 16 after)
	// and every refused row has a later valid row, so 1 flush converges.
	require.NoError(t, FlushTokenRoutingMetrics(context.Background()))

	assert.Len(t, stored, validCount)
	tokenRoutingMetricAggregates.Lock()
	assert.Empty(t, tokenRoutingMetricAggregates.rows)
	tokenRoutingMetricAggregates.Unlock()
}

func TestTokenRoutingMetricMidFlushOutageRetainsRemainingRows(t *testing.T) {
	resetTokenRoutingMetricState(t, 1024)
	prevDB := model.DB
	prevBatch := recordTokenRoutingMetricsBatch
	prevRow := recordTokenRoutingMetricRow
	model.DB = &gorm.DB{}
	t.Cleanup(func() {
		model.DB = prevDB
		recordTokenRoutingMetricsBatch = prevBatch
		recordTokenRoutingMetricRow = prevRow
	})

	connErr := errors.New("connection refused")
	batchCalls := 0
	rowCalls := 0
	written := 0
	recordTokenRoutingMetricsBatch = func(ctx context.Context, rows []model.TokenRoutingMetric) error {
		batchCalls++
		if batchCalls == 1 {
			written += len(rows)
			return nil
		}
		return connErr
	}
	recordTokenRoutingMetricRow = func(ctx context.Context, channelID int, modelName, group string, bucketTs, requestCount, successCount, totalLatencyMs int64) error {
		rowCalls++
		return connErr
	}

	const totalKeys = 773
	for i := range totalKeys {
		recordTokenRoutingObservation(1, fmt.Sprintf("m-%04d", i), "g", true, 10*time.Millisecond)
	}

	require.ErrorIs(t, FlushTokenRoutingMetrics(context.Background()), connErr)
	assert.Equal(t, model.TokenRoutingMetricBatchSize, written)
	assert.LessOrEqual(t, rowCalls, tokenRoutingMetricMaxConsecutiveRowErrorsAfterSuccess)
	assert.Equal(t, tokenRoutingMetricMaxConsecutiveRowErrorsAfterSuccess, rowCalls)

	tokenRoutingMetricAggregates.Lock()
	defer tokenRoutingMetricAggregates.Unlock()
	assert.Len(t, tokenRoutingMetricAggregates.rows, totalKeys-model.TokenRoutingMetricBatchSize)
}

func TestTokenRoutingMetricRefusedRowInMiddleDropped(t *testing.T) {
	resetTokenRoutingMetricState(t, 64)
	prevDB := model.DB
	prevBatch := recordTokenRoutingMetricsBatch
	prevRow := recordTokenRoutingMetricRow
	model.DB = &gorm.DB{}
	t.Cleanup(func() {
		model.DB = prevDB
		recordTokenRoutingMetricsBatch = prevBatch
		recordTokenRoutingMetricRow = prevRow
	})

	written := map[string]bool{}
	recordTokenRoutingMetricsBatch = func(ctx context.Context, rows []model.TokenRoutingMetric) error {
		return errors.New("chunk contains refused row")
	}
	recordTokenRoutingMetricRow = func(ctx context.Context, channelID int, modelName, group string, bucketTs, requestCount, successCount, totalLatencyMs int64) error {
		if modelName == "m-1" {
			return errors.New("row refused")
		}
		written[modelName] = true
		return nil
	}

	recordTokenRoutingObservation(1, "m-0", "g", true, 10*time.Millisecond)
	recordTokenRoutingObservation(1, "m-1", "g", true, 10*time.Millisecond)
	recordTokenRoutingObservation(1, "m-2", "g", true, 10*time.Millisecond)

	require.NoError(t, FlushTokenRoutingMetrics(context.Background()))
	assert.Equal(t, map[string]bool{"m-0": true, "m-2": true}, written)

	tokenRoutingMetricAggregates.Lock()
	defer tokenRoutingMetricAggregates.Unlock()
	assert.Empty(t, tokenRoutingMetricAggregates.rows)
}

func TestTokenRoutingMetricRefusedRowsAtEndMergedBack(t *testing.T) {
	resetTokenRoutingMetricState(t, 64)
	prevDB := model.DB
	prevBatch := recordTokenRoutingMetricsBatch
	prevRow := recordTokenRoutingMetricRow
	model.DB = &gorm.DB{}
	t.Cleanup(func() {
		model.DB = prevDB
		recordTokenRoutingMetricsBatch = prevBatch
		recordTokenRoutingMetricRow = prevRow
	})

	rowErr := errors.New("tail failure")
	written := map[string]bool{}
	recordTokenRoutingMetricsBatch = func(ctx context.Context, rows []model.TokenRoutingMetric) error {
		return rowErr
	}
	recordTokenRoutingMetricRow = func(ctx context.Context, channelID int, modelName, group string, bucketTs, requestCount, successCount, totalLatencyMs int64) error {
		if modelName >= "m-2" {
			return rowErr
		}
		written[modelName] = true
		return nil
	}

	for i := range 4 {
		recordTokenRoutingObservation(1, fmt.Sprintf("m-%d", i), "g", true, 10*time.Millisecond)
	}

	require.ErrorIs(t, FlushTokenRoutingMetrics(context.Background()), rowErr)
	assert.Equal(t, map[string]bool{"m-0": true, "m-1": true}, written)

	tokenRoutingMetricAggregates.Lock()
	defer tokenRoutingMetricAggregates.Unlock()
	assert.Len(t, tokenRoutingMetricAggregates.rows, 2)
}

func TestTokenRoutingMetricAfterSuccessConsecutiveFailureBounds(t *testing.T) {
	t.Run("17 consecutive refused rows after a success stop at 16 and merge back rest", func(t *testing.T) {
		resetTokenRoutingMetricState(t, 64)
		prevDB := model.DB
		prevBatch := recordTokenRoutingMetricsBatch
		prevRow := recordTokenRoutingMetricRow
		model.DB = &gorm.DB{}
		t.Cleanup(func() {
			model.DB = prevDB
			recordTokenRoutingMetricsBatch = prevBatch
			recordTokenRoutingMetricRow = prevRow
		})

		rowErr := errors.New("refused")
		rowFailures := 0
		written := map[string]bool{}
		recordTokenRoutingMetricsBatch = func(ctx context.Context, rows []model.TokenRoutingMetric) error {
			return rowErr
		}
		recordTokenRoutingMetricRow = func(ctx context.Context, channelID int, modelName, group string, bucketTs, requestCount, successCount, totalLatencyMs int64) error {
			if strings.HasPrefix(modelName, "b-refused-") {
				rowFailures++
				return rowErr
			}
			written[modelName] = true
			return nil
		}

		recordTokenRoutingObservation(1, "a-ok", "g", true, 10*time.Millisecond)
		for i := range 17 {
			recordTokenRoutingObservation(1, fmt.Sprintf("b-refused-%02d", i), "g", true, 10*time.Millisecond)
		}
		recordTokenRoutingObservation(1, "c-after", "g", true, 10*time.Millisecond)

		require.ErrorIs(t, FlushTokenRoutingMetrics(context.Background()), rowErr)
		assert.Equal(t, tokenRoutingMetricMaxConsecutiveRowErrorsAfterSuccess, rowFailures)
		assert.Equal(t, map[string]bool{"a-ok": true}, written)

		tokenRoutingMetricAggregates.Lock()
		defer tokenRoutingMetricAggregates.Unlock()
		assert.Len(t, tokenRoutingMetricAggregates.rows, 18)
	})

	t.Run("15 consecutive refused rows followed by valid are stepped over and dropped", func(t *testing.T) {
		resetTokenRoutingMetricState(t, 64)
		prevDB := model.DB
		prevBatch := recordTokenRoutingMetricsBatch
		prevRow := recordTokenRoutingMetricRow
		model.DB = &gorm.DB{}
		t.Cleanup(func() {
			model.DB = prevDB
			recordTokenRoutingMetricsBatch = prevBatch
			recordTokenRoutingMetricRow = prevRow
		})

		rowErr := errors.New("refused")
		written := map[string]bool{}
		recordTokenRoutingMetricsBatch = func(ctx context.Context, rows []model.TokenRoutingMetric) error {
			return rowErr
		}
		recordTokenRoutingMetricRow = func(ctx context.Context, channelID int, modelName, group string, bucketTs, requestCount, successCount, totalLatencyMs int64) error {
			if strings.HasPrefix(modelName, "b-refused-") {
				return rowErr
			}
			written[modelName] = true
			return nil
		}

		recordTokenRoutingObservation(1, "a-ok", "g", true, 10*time.Millisecond)
		for i := range 15 {
			recordTokenRoutingObservation(1, fmt.Sprintf("b-refused-%02d", i), "g", true, 10*time.Millisecond)
		}
		recordTokenRoutingObservation(1, "c-after", "g", true, 10*time.Millisecond)

		require.NoError(t, FlushTokenRoutingMetrics(context.Background()))
		assert.Equal(t, map[string]bool{"a-ok": true, "c-after": true}, written)

		tokenRoutingMetricAggregates.Lock()
		defer tokenRoutingMetricAggregates.Unlock()
		assert.Empty(t, tokenRoutingMetricAggregates.rows)
	})
}
