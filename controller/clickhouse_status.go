package controller

import (
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type clickHouseStatus struct {
	SampledAt   *time.Time `json:"sampled_at"`
	DisplayLogs struct {
		Backend                          common.DatabaseType `json:"backend"`
		SeparateDatabase                 bool                `json:"separate_database"`
		RetentionDays                    *int                `json:"retention_days"`
		ConnectionState                  string              `json:"connection_state"`
		LastSuccessfulPageReadAt         *time.Time          `json:"last_successful_page_read_at"`
		LastSuccessfulPageReadDurationMS *int64              `json:"last_successful_page_read_duration_ms"`
		LastFailedPageReadAt             *time.Time          `json:"last_failed_page_read_at"`
		SuccessfulPageReadRemainingMS    *int64              `json:"successful_page_read_remaining_ms"`
		FailedPageReadRemainingMS        *int64              `json:"failed_page_read_remaining_ms"`
	} `json:"display_logs"`
	AnalyticsExport struct {
		PGProducerEnabled bool       `json:"pg_producer_enabled"`
		WorkerState       string     `json:"worker_state"`
		Pending           *int64     `json:"pending"`
		LastSuccessAt     *time.Time `json:"last_success_at"`
	} `json:"analytics_export"`
	Reconciliation struct {
		State         string     `json:"state"`
		LastCheckedAt *time.Time `json:"last_checked_at"`
	} `json:"reconciliation"`
}

// GetClickHouseStatus reports configuration and recent passive read evidence,
// not storage health. It issues no log, exporter, or reconciliation query.
func GetClickHouseStatus(c *gin.Context) {
	var status clickHouseStatus
	status.DisplayLogs.Backend = common.LogDatabaseType()
	status.DisplayLogs.SeparateDatabase = model.LOG_DB != nil && model.LOG_DB != model.DB
	status.DisplayLogs.ConnectionState = "not_configured"
	if status.DisplayLogs.Backend == common.DatabaseTypeClickHouse {
		// Match startup's desired retention setting without logging its raw input
		// or claiming that the database has applied it.
		days, err := strconv.Atoi(os.Getenv("LOG_SQL_CLICKHOUSE_TTL_DAYS"))
		if err != nil || days < 0 {
			days = 0
		}
		status.DisplayLogs.RetentionDays = &days
		status.DisplayLogs.ConnectionState = "unknown"
		logs := &status.DisplayLogs
		evidence := model.RecentClickHouseDisplayLogPageReadEvidence(time.Now())
		logs.LastSuccessfulPageReadAt = evidence.SuccessAt
		logs.LastSuccessfulPageReadDurationMS = evidence.DurationMS
		logs.LastFailedPageReadAt = evidence.FailureAt
		logs.SuccessfulPageReadRemainingMS = evidence.SuccessRemainingMS
		logs.FailedPageReadRemainingMS = evidence.FailureRemainingMS
	}
	status.AnalyticsExport.PGProducerEnabled = os.Getenv("BILLING_SHADOW_PROJECTION_ENABLED") == "true"
	status.AnalyticsExport.WorkerState = "unknown"
	status.Reconciliation.State = "unknown"
	c.JSON(http.StatusOK, gin.H{"success": true, "data": status})
}
