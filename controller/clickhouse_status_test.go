package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestClickHouseStatusSeparatesConfigurationFromObservations(t *testing.T) {
	oldDB, oldLogDB, oldLogType := model.DB, model.LOG_DB, common.LogDatabaseType()
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetLogDatabaseType(oldLogType)
	})
	engine := gin.New()
	engine.GET("/status", GetClickHouseStatus)

	for _, tc := range []struct {
		name      string
		backend   common.DatabaseType
		separate  bool
		retention string
		producer  string
		want      string
	}{
		{
			name: "primary log fallback", backend: common.DatabaseTypePostgreSQL,
			retention: "45", producer: "false",
			want: `{"success":true,"data":{
				"sampled_at":null,
				"display_logs":{"backend":"postgres","separate_database":false,"retention_days":null,"connection_state":"not_configured","last_successful_page_read_at":null,"last_successful_page_read_duration_ms":null,"last_failed_page_read_at":null,"successful_page_read_remaining_ms":null,"failed_page_read_remaining_ms":null},
				"analytics_export":{"pg_producer_enabled":false,"worker_state":"unknown","pending":null,"last_success_at":null},
				"reconciliation":{"state":"unknown","last_checked_at":null}
			}}`,
		},
		{
			name: "configured display storage", backend: common.DatabaseTypeClickHouse,
			separate: true, retention: "45", producer: "true",
			want: `{"success":true,"data":{
				"sampled_at":null,
				"display_logs":{"backend":"clickhouse","separate_database":true,"retention_days":45,"connection_state":"unknown","last_successful_page_read_at":null,"last_successful_page_read_duration_ms":null,"last_failed_page_read_at":null,"successful_page_read_remaining_ms":null,"failed_page_read_remaining_ms":null},
				"analytics_export":{"pg_producer_enabled":true,"worker_state":"unknown","pending":null,"last_success_at":null},
				"reconciliation":{"state":"unknown","last_checked_at":null}
			}}`,
		},
		{
			name: "malformed retention", backend: common.DatabaseTypeClickHouse,
			separate: true, retention: "synthetic-sensitive-ttl-value",
			want: `{"success":true,"data":{
				"sampled_at":null,
				"display_logs":{"backend":"clickhouse","separate_database":true,"retention_days":0,"connection_state":"unknown","last_successful_page_read_at":null,"last_successful_page_read_duration_ms":null,"last_failed_page_read_at":null,"successful_page_read_remaining_ms":null,"failed_page_read_remaining_ms":null},
				"analytics_export":{"pg_producer_enabled":false,"worker_state":"unknown","pending":null,"last_success_at":null},
				"reconciliation":{"state":"unknown","last_checked_at":null}
			}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LOG_SQL_DSN", "synthetic-sensitive-log-dsn")
			t.Setenv("LOG_SQL_CLICKHOUSE_TTL_DAYS", tc.retention)
			t.Setenv("BILLING_SHADOW_PROJECTION_ENABLED", tc.producer)
			t.Setenv("BILLING_EXPORT_CH_PASSWORD", "synthetic-sensitive-export-password")
			t.Setenv("BILLING_EXPORT_CH_ENDPOINT", "https://synthetic-private-host.invalid")
			common.SetLogDatabaseType(tc.backend)

			// Inert objects make this a metadata-only test: no driver, dial, or probe.
			model.DB = &gorm.DB{}
			model.LOG_DB = model.DB
			if tc.separate {
				model.LOG_DB = &gorm.DB{}
			}
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/status", nil))
			require.Equal(t, http.StatusOK, recorder.Code)
			require.JSONEq(t, tc.want, recorder.Body.String())
		})
	}
}
