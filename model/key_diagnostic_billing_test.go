package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestKeyDiagnosticSpeedReceiptReadbackPostgres(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 2000, 0, 0)
	require.NoError(t, DB.AutoMigrate(&BillingFinalization{}))
	event := f.event("iq", 375)
	event.RequestID = "diag-" + common.GetUUID()
	event.EventID = "speed:settle:" + event.RequestID
	run := ModelTestRun{UserID: f.user.Id, TokenID: f.key.Id, Model: event.ModelName, RequestID: event.RequestID, Status: "completed"}
	read := func(r ModelTestRun) KeyDiagnosticBill {
		return ReadKeyDiagnosticBills(t.Context(), r.UserID, []ModelTestRun{r})[r.RequestID]
	}
	meta := NewLogOther()
	meta.SetAdmin("usage_billing_path", "upstream")
	meta.SetAdmin("accounting_mode", "speed_first")
	meta.SetAdmin("accounting_event", event.EventID)
	log := Log{
		UserId: f.user.Id, TokenId: f.key.Id, Type: LogTypeConsume,
		RequestId: event.RequestID, Quota: event.Quota, Other: meta.JSONString(),
		PromptTokens: event.PromptTokens, CompletionTokens: event.CompletionTokens,
	}
	require.NoError(t, LOG_DB.Create(&log).Error)
	require.Empty(t, read(run).Status, "a display log is not proof of settlement")
	_, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{event})
	require.NoError(t, err)
	got := read(run)
	require.Equal(t, BillingSettled, got.Status)
	require.Equal(t, 375, *got.Quota)
	require.Equal(t, &KeyDiagnosticUsage{PromptTokens: 10, CompletionTokens: 20}, got.Usage)
	other := run
	other.TokenID++
	require.Empty(t, read(other).Status)
	other = run
	other.UserID++
	require.Empty(t, read(other).Status)
	require.NoError(t, LOG_DB.Model(&log).Update("prompt_tokens", 999).Error)
	require.Nil(t, read(run).Usage, "do not claim mismatched usage")
	require.Equal(t, BillingSettled, read(run).Status)
	meta.SetAdmin("accounting_event", "wrong")
	require.NoError(t, LOG_DB.Model(&log).Updates(map[string]any{"prompt_tokens": 10, "other": meta.JSONString()}).Error)
	require.Nil(t, read(run).Usage)
	require.NoError(t, LOG_DB.Delete(&log).Error)
	require.Nil(t, read(run).Usage)
	require.Equal(t, 375, *read(run).Quota)
	extra := SpeedBillingReceipt{EventID: "other:" + event.RequestID, UserID: f.user.Id, TokenID: f.key.Id, RequestID: event.RequestID, Adjustment: true, Quota: -1}
	require.NoError(t, DB.Create(&extra).Error)
	require.Empty(t, read(run).Status, "ambiguous accounting must stay unconfirmed")
}

func TestKeyDiagnosticSettlementSourcesPostgres(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 2000, 0, 0)
	require.NoError(t, DB.AutoMigrate(&BillingFinalization{}))
	makeRun := func() ModelTestRun {
		return ModelTestRun{UserID: f.user.Id, TokenID: f.key.Id, RequestID: "diag-" + common.GetUUID(), Status: "completed"}
	}
	zero, wrong, pending, refunded := makeRun(), makeRun(), makeRun(), makeRun()
	for _, run := range []ModelTestRun{zero, wrong, pending, refunded} {
		receipt := SpeedBillingReceipt{EventID: "speed:settle:" + run.RequestID, RequestID: run.RequestID, UserID: f.user.Id, TokenID: f.key.Id, Quota: 100}
		if run.RequestID == wrong.RequestID {
			receipt.EventID = "speed:other:" + run.RequestID
		}
		if run.RequestID == zero.RequestID {
			receipt.Quota = 0
		}
		require.NoError(t, DB.Create(&receipt).Error)
	}
	for _, run := range []ModelTestRun{pending, refunded} {
		strict := BillingFinalization{RequestID: run.RequestID, UserID: f.user.Id, TokenID: f.key.Id, State: BillingSettlementReview}
		if run.RequestID == refunded.RequestID {
			strict.State = BillingRefunded
		}
		require.NoError(t, DB.Create(&strict).Error)
		t.Cleanup(func() { require.NoError(t, DB.Delete(&strict).Error) })
	}
	bills := ReadKeyDiagnosticBills(t.Context(), f.user.Id, []ModelTestRun{zero, wrong, pending, refunded})
	require.Len(t, bills, 2)
	require.NotContains(t, bills, wrong.RequestID)
	require.NotContains(t, bills, pending.RequestID)
	require.Equal(t, BillingSettled, bills[zero.RequestID].Status)
	require.Equal(t, 0, *bills[zero.RequestID].Quota)
	require.Equal(t, BillingRefunded, bills[refunded.RequestID].Status)
	require.Equal(t, 0, *bills[refunded.RequestID].Quota)
}
