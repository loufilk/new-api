package operation_setting

import (
	"math"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/setting/config"
	"github.com/stretchr/testify/require"
)

func preserveQuotaSnapshotOptions(t *testing.T) {
	t.Helper()
	before := SnapshotQuotaSetting()
	t.Cleanup(func() {
		found, err := config.GlobalConfig.Update("quota_setting", map[string]string{
			"output_reserve_mode":           before.OutputReserveMode,
			"enable_free_model_pre_consume": strconv.FormatBool(before.EnableFreeModelPreConsume),
			"trust_quota_usd":               strconv.FormatFloat(before.TrustQuotaUSD, 'g', -1, 64),
			"pre_consume_multiplier":        strconv.FormatFloat(before.PreConsumeMultiplier, 'g', -1, 64),
		})
		require.NoError(t, err)
		require.True(t, found)
	})
}

func setQuotaSnapshotOptions(t *testing.T, values map[string]string) {
	t.Helper()
	found, err := config.GlobalConfig.Update("quota_setting", values)
	require.NoError(t, err)
	require.True(t, found)
}

func TestQuotaSettingSnapshotIsDetached(t *testing.T) {
	preserveQuotaSnapshotOptions(t)
	setQuotaSnapshotOptions(t, map[string]string{
		"output_reserve_mode": "observe", "pre_consume_multiplier": "2",
		"enable_free_model_pre_consume": "true", "trust_quota_usd": "10",
	})
	captured := SnapshotQuotaSetting()
	setQuotaSnapshotOptions(t, map[string]string{
		"output_reserve_mode": "enforce", "pre_consume_multiplier": "3",
		"enable_free_model_pre_consume": "false", "trust_quota_usd": "20",
	})
	require.Equal(t, QuotaSetting{
		OutputReserveMode: "observe", PreConsumeMultiplier: 2,
		EnableFreeModelPreConsume: true, TrustQuotaUSD: 10,
	}, captured)
	require.Equal(t, QuotaSetting{
		OutputReserveMode: "enforce", PreConsumeMultiplier: 3,
		EnableFreeModelPreConsume: false, TrustQuotaUSD: 20,
	}, SnapshotQuotaSetting())
	value, err := captured.InputPreConsumeMultiplier()
	require.NoError(t, err)
	require.Equal(t, 2.0, value)
	value, err = InputPreConsumeMultiplier()
	require.NoError(t, err)
	require.Equal(t, 3.0, value)
}

func TestQuotaSettingSnapshotMultiplierValidationIsUnchanged(t *testing.T) {
	for _, value := range []float64{0, -1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		got, err := (QuotaSetting{PreConsumeMultiplier: value}).InputPreConsumeMultiplier()
		require.EqualError(t, err, "pre-consume multiplier must be a finite number greater than zero")
		require.Zero(t, got)
	}
	for _, value := range []float64{0.25, 1, 3, math.MaxFloat64} {
		got, err := (QuotaSetting{PreConsumeMultiplier: value}).InputPreConsumeMultiplier()
		require.NoError(t, err)
		require.Equal(t, value, got) // The caller, not this validator, owns max(1, value).
	}
}

// Run without t.Parallel: the production option manager is package-global.
// The concurrent writer uses the real manager lock, not raw test field writes.
func TestQuotaSettingSnapshotNeverMixesAtomicUpdateFields(t *testing.T) {
	preserveQuotaSnapshotOptions(t)
	setQuotaSnapshotOptions(t, map[string]string{"output_reserve_mode": "observe", "pre_consume_multiplier": "2"})
	stop, done := make(chan struct{}), make(chan struct{})
	errors := make(chan error, 1)
	go func() {
		defer close(done)
		for {
			for _, pair := range []map[string]string{
				{"output_reserve_mode": "observe", "pre_consume_multiplier": "2"},
				{"output_reserve_mode": "enforce", "pre_consume_multiplier": "3"},
			} {
				select {
				case <-stop:
					return
				default:
				}
				_, err := config.GlobalConfig.Update("quota_setting", pair)
				if err != nil {
					errors <- err
					return
				}
			}
		}
	}()
	defer func() {
		close(stop)
		<-done
		select {
		case err := <-errors:
			require.NoError(t, err)
		default:
		}
	}()
	for i := 0; i < 2000; i++ {
		q := SnapshotQuotaSetting()
		require.True(t, q.OutputReserveMode == "observe" && q.PreConsumeMultiplier == 2 ||
			q.OutputReserveMode == "enforce" && q.PreConsumeMultiplier == 3)
	}
}
