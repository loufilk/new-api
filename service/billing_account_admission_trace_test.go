package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAccountAdmissionTraceDoesNotInferSelectionFromRequestOrBudget(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Request.Header.Set("X-Account-Admission-Writer-Generation", "999")
	c.Set("account_admission", map[string]any{"writer_generation": 999, "response_received": true})
	info := &relaycommon.RelayInfo{
		ChannelMeta:       &relaycommon.ChannelMeta{ChannelBaseUrl: "https://api.openai.com"},
		OutputReservation: &relaycommon.OutputReservationState{Mode: "enforce", Status: "reserved", EstimatedQuota: 100},
	}
	for _, ordinarySession := range []bool{false, true} {
		if ordinarySession {
			info.Billing = &BillingSession{relayInfo: info}
		}
		other := model.NewLogOther()
		AppendRelayLogAdminInfo(c, info, other)
		admin := other.Snapshot()["admin_info"].(map[string]any)
		require.Contains(t, admin, "output_reservation")
		require.NotContains(t, admin, "account_admission", "output reserve enforcement is not account admission evidence")
	}
}
