package controller

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

const (
	selfLogStatSchemaProbe = iota
	selfLogStatCombinedLogs
	selfLogStatRateOnly
	selfLogStatOther
	selfLogStatStatementKinds
)

type selfLogStatStatementCounts [selfLogStatStatementKinds]atomic.Int64

type selfLogStatStatementSummary [selfLogStatStatementKinds]int64

func (summary selfLogStatStatementSummary) total() int64 {
	var n int64
	for _, count := range summary {
		n += count
	}
	return n
}

func (summary selfLogStatStatementSummary) String() string {
	return fmt.Sprintf("schema_probe=%d combined_logs=%d rate_only=%d other=%d",
		summary[selfLogStatSchemaProbe], summary[selfLogStatCombinedLogs], summary[selfLogStatRateOnly], summary[selfLogStatOther])
}

// record classifies only the statement template and the fixed schema marker.
// No raw SQL or values are retained or included in test output.
func (counts *selfLogStatStatementCounts) record(tx *gorm.DB) {
	class := selfLogStatOther
	if stmt := tx.Statement; stmt != nil {
		template := strings.ToLower(strings.Join(strings.Fields(stmt.SQL.String()), " "))
		switch {
		case strings.HasPrefix(template, "select to_regclass(") &&
			strings.HasSuffix(template, ") is not null") && len(stmt.Vars) == 1:
			if table, ok := stmt.Vars[0].(string); ok && table == "speed_billing_usage_buckets" {
				class = selfLogStatSchemaProbe
			}
		case strings.HasPrefix(template, "select historical.quota, recent.rpm, recent.tpm from (") &&
			strings.Contains(template, ") as historical cross join ("):
			class = selfLogStatCombinedLogs
		case strings.HasPrefix(template, "select count(*) rpm, ") && strings.Contains(template, ` from "logs"`):
			class = selfLogStatRateOnly
		}
	}
	counts[class].Add(1)
}

// Take only after the requests for this phase have completed.
func (counts *selfLogStatStatementCounts) take() selfLogStatStatementSummary {
	var summary selfLogStatStatementSummary
	for i := range counts {
		summary[i] = counts[i].Swap(0)
	}
	return summary
}

func TestSelfLogStatHTTPPostgres(t *testing.T) {
	dsn := os.Getenv("AUDIT_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires disposable loopback AUDIT_POSTGRES_DSN")
	}
	gin.SetMode(gin.TestMode)
	db, _ := newAuditTestDatabase(t, "postgres", dsn)
	// Diagnostics below replace raw GORM SQL output for this fixture.
	db = db.Session(&gorm.Session{Logger: db.Logger.LogMode(gormlogger.Silent)})
	useLogExportDatabases(t, db, db, common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	// Assert the ordinary logs-only schema without priming the application cache.
	var logsOnly bool
	require.NoError(t, db.Raw("SELECT to_regclass(?) IS NULL AND to_regclass(?) IS NULL",
		"speed_billing_usage_buckets", "speed_billing_receipts").Scan(&logsOnly).Error)
	require.True(t, logsOnly, "ordinary fixture must not contain speed-usage tables")
	now := time.Now().Unix()
	for _, row := range []model.Log{
		{UserId: 701, Type: model.LogTypeConsume, CreatedAt: now - 500, Quota: 11},
		{UserId: 702, Type: model.LogTypeConsume, CreatedAt: now - 500, Quota: 29},
		{UserId: 701, Type: model.LogTypeConsume, CreatedAt: now - 5, PromptTokens: 13},
		{UserId: 702, Type: model.LogTypeConsume, CreatedAt: now - 5, PromptTokens: 17},
	} {
		require.NoError(t, db.Create(&row).Error)
	}
	var statements selfLogStatStatementCounts
	const callback = "self_log_stat_http_count"
	// gorm:row builds SQL; the processor clears it after all row callbacks.
	require.NoError(t, db.Callback().Row().After("gorm:row").Register(callback, statements.record))
	t.Cleanup(func() { require.NoError(t, db.Callback().Row().Remove(callback)) })
	query := fmt.Sprintf("start_timestamp=%d&end_timestamp=%d", now-600, now-400)
	// Caller-visible entry point, two authenticated identities, concurrent cold
	// requests, and forged admin-only user/channel filters and raw-URL noise.
	type result struct {
		id       int
		response *httptest.ResponseRecorder
	}
	results := make(chan result, 16)
	var wg sync.WaitGroup
	started := time.Now()
	for i := range 16 {
		wg.Go(func() {
			id := 701 + i%2
			response := usageLogRequest(GetLogsSelfStat, id, "ignored-username", query+fmt.Sprintf("&user_id=%d&channel=999&noise=%d", 1403-id, i))
			results <- result{id, response}
		})
	}
	wg.Wait()
	elapsed := time.Since(started).Round(time.Millisecond)
	close(results)
	coldSummary := statements.take()
	t.Logf("self-log-stat cold SQL: %s; elapsed=%s", coldSummary, elapsed)
	for result := range results {
		require.Equal(t, http.StatusOK, result.response.Code)
		var body struct {
			Success bool       `json:"success"`
			Data    model.Stat `json:"data"`
		}
		require.NoError(t, common.Unmarshal(result.response.Body.Bytes(), &body))
		require.True(t, body.Success)
		want := model.Stat{Quota: 11, Rpm: 1, Tpm: 13}
		if result.id == 702 {
			want = model.Stat{Quota: 29, Rpm: 1, Tpm: 17}
		}
		assert.Equal(t, want, body.Data)
	}
	assert.EqualValues(t, 2, coldSummary[selfLogStatCombinedLogs], "one cold log aggregate per authenticated user, not per URL; %s", coldSummary)
	assert.LessOrEqual(t, coldSummary[selfLogStatSchemaProbe], int64(1), "one shared schema lookup at most for the main DB; %s", coldSummary)
	assert.Zero(t, coldSummary[selfLogStatRateOnly], "the combined cold reads seed the rate cache; %s", coldSummary)
	assert.Zero(t, coldSummary[selfLogStatOther], "unexplained SQL is outside the ordinary budget; %s", coldSummary)
	assert.Equal(t, http.StatusUnauthorized, usageLogRequest(GetLogsSelfStat, 0, "", query).Code)
	unauthorizedSummary := statements.take()
	assert.Zero(t, unauthorizedSummary.total(), "unauthorized requests cannot reach cached data or SQL; %s", unauthorizedSummary)
	// A valid replacement-character filter must not mask PostgreSQL's rejection
	// of a raw invalid UTF-8 filter through a JSON-normalized cache key.
	validUTF8 := usageLogRequest(GetLogsSelfStat, 701, "", query+"&token_name=%EF%BF%BD")
	assert.Contains(t, validUTF8.Body.String(), `"success":true`)
	invalidUTF8 := usageLogRequest(GetLogsSelfStat, 701, "", query+"&token_name=%FF")
	assert.Contains(t, invalidUTF8.Body.String(), `"success":false`)
	settings := operation_setting.GetLogSetting()
	before := *settings
	t.Cleanup(func() { *settings = before })
	settings.MaxRangeDays = 365
	wide := fmt.Sprintf("start_timestamp=%d&end_timestamp=%d", now-2*86400, now)
	ok := callLogHandler(t, GetLogsSelfStat, 701, common.RoleCommonUser, wide)[0]
	require.Equal(t, true, ok["success"])
	statements.take()
	settings.MaxRangeDays = 1
	denied := callLogHandler(t, GetLogsSelfStat, 701, common.RoleCommonUser, wide)[0]
	assert.Equal(t, false, denied["success"])
	assert.NotContains(t, denied, "data")
	deniedSummary := statements.take()
	assert.Zero(t, deniedSummary.total(), "range-policy validation runs before a warm cache hit; %s", deniedSummary)
}

func TestSelfLogStatRangeOverflow(t *testing.T) {
	_, err := limitLogTimeRangeWithMax(math.MinInt64, 1700000000, 86400)
	require.Error(t, err)
	start, err := limitLogTimeRangeWithMax(1700000000-86400, 1700000000, 86400)
	require.NoError(t, err)
	assert.EqualValues(t, 1700000000-86400, start)
	start, err = limitLogTimeRangeWithMax(math.MinInt64, math.MinInt64, 86400)
	require.NoError(t, err)
	assert.EqualValues(t, math.MinInt64, start)
}

func TestSelfLogStatDefaultRangeSaturates(t *testing.T) {
	start, err := limitLogTimeRangeWithMax(0, math.MinInt64, 86400)
	require.NoError(t, err)
	assert.EqualValues(t, math.MinInt64, start)
	_, err = limitLogTimeRangeWithMax(0, 1700000000, 0)
	require.Error(t, err)
}
