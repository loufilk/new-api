package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSpeedBillingAccountExhausted(t *testing.T) {
	const now = int64(1_800_000_000)
	running := func(total, used int64) SpeedBillingSubscription {
		return SpeedBillingSubscription{ID: 1, AmountTotal: total, AmountUsed: used, EndTime: now + 3600}
	}
	tests := []struct {
		name    string
		account SpeedBillingAccount
		want    bool
	}{
		{"empty wallet", SpeedBillingAccount{}, true},
		{"wallet in debt", SpeedBillingAccount{Paid: -5_500_000}, true},
		{"debt larger than bonus and reward", SpeedBillingAccount{Paid: -300, Bonus: 100, Reward: 100}, true},
		{"paid balance", SpeedBillingAccount{Paid: 1}, false},
		{"bonus alone can pay for a bonus model", SpeedBillingAccount{Bonus: 1}, false},
		{"reward covers the debt", SpeedBillingAccount{Paid: -100, Reward: 101}, false},
		{"subscription with quota left", SpeedBillingAccount{Paid: -100, Subscriptions: []SpeedBillingSubscription{running(1000, 999)}}, false},
		{"unlimited subscription", SpeedBillingAccount{Subscriptions: []SpeedBillingSubscription{running(0, 12345)}}, false},
		{"used up subscription", SpeedBillingAccount{Subscriptions: []SpeedBillingSubscription{running(1000, 1000)}}, true},
		{"ended subscription", SpeedBillingAccount{Subscriptions: []SpeedBillingSubscription{{ID: 1, AmountTotal: 1000, EndTime: now}}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.account.Exhausted(now))
		})
	}
}
