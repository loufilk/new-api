package model

// SpeedTaskBillingMode is persisted with new tasks. Pollers follow this marker
// even when the process default is changed back to strict billing.
const SpeedTaskBillingMode = "soleapi_speed_v1"

// SpeedTaskBillingSnapshot preserves the original request, token, funding
// source, subscription period and quote event without a request-time PG hold.
// Event.Quota is the initial asynchronous charge, not the mutable final quota.
type SpeedTaskBillingSnapshot struct {
	Mode  string            `json:"mode"`
	Event SpeedBillingEvent `json:"event"`
}

func (t *Task) HasSpeedBilling() bool {
	return t != nil && t.PrivateData.FinancialVersion == 3 &&
		t.PrivateData.SpeedBilling != nil && t.PrivateData.SpeedBilling.Mode == SpeedTaskBillingMode
}

func (m *Midjourney) HasSpeedBilling() bool {
	return m != nil && m.SpeedBilling != nil && m.SpeedBilling.Mode == SpeedTaskBillingMode
}
