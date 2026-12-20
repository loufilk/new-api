package service

import (
	"context"
	"errors"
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
	assert.Equal(t, tokenRoutingMetricMaxConsecutiveRowErrors, rowCalls, "must stop after 3 consecutive single-row failures")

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
