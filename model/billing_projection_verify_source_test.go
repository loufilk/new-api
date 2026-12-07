package model

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingprojection"
	"github.com/stretchr/testify/require"
)

// SOURCE ONLY, UNRUN. All observations below are deliberately synthetic.
func projectionVerificationSourceFixture(t *testing.T) (billingprojection.Config, billingprojection.ClickHouseTarget, BillingProjectionSink, []string, []BillingProjectionEvent) {
	t.Helper()
	cfg := billingprojection.Config{Endpoint: "https://analytics.example", AllowedHostname: "analytics.example", Database: "analytics",
		Table: "billing_events", Namespace: "fixture_pg_v1"}
	target, err := billingprojection.CanonicalClickHouseTarget(cfg)
	require.NoError(t, err)
	bound := BillingProjectionSink{SinkID: "fixture-sink", DestinationHash: target.DestinationHash()}
	ids := []string{"fixture:a", "fixture-b"}
	events := []BillingProjectionEvent{
		{RequestID: "fixture-b", UserID: 100, TokenID: 543210, Source: "wallet", ActualQuota: 33, SettledAt: 100, Version: 1},
		{RequestID: "fixture:a", UserID: 100, TokenID: 987654, Source: "subscription", ActualQuota: 0, SettledAt: 101, Version: 1},
	}
	for i := range events {
		events[i].PayloadHash = billingProjectionHash(events[i])
	}
	return cfg, target, bound, ids, events
}

func TestOfflineProjectionVerificationSourceExactWireWithoutKeyIdentity(t *testing.T) {
	cfg, target, bound, ids, events := projectionVerificationSourceFixture(t)
	got, err := validateOfflineBillingProjectionSource(bound.SinkID, target, ids, bound, events)
	require.NoError(t, err, "synthetic coherent rows are not a proof of persistence")
	require.Equal(t, bound.SinkID, got.sinkID)
	require.Equal(t, target, got.target)
	require.Equal(t, []string{"fixture-b", "fixture:a"}, got.requestIDs)
	require.Len(t, got.rows, 2)
	for i, event := range events {
		want := billingprojection.Event{Namespace: cfg.Namespace, RequestID: event.RequestID, UserID: event.UserID,
			Source: event.Source, ActualQuota: event.ActualQuota, SettledAt: event.SettledAt, Version: event.Version}
		require.NoError(t, want.Seal())
		require.Equal(t, want, got.rows[i])
		require.NotEqual(t, event.PayloadHash, got.rows[i].PayloadHash)
	}
	// Changing only the PG-private original Key ID and resealing the synthetic
	// PG evidence cannot change any exported wire byte.
	privateFingerprint := events[0].PayloadHash
	events[0].TokenID++
	events[0].PayloadHash = billingProjectionHash(events[0])
	require.NotEqual(t, privateFingerprint, events[0].PayloadHash)
	second, err := validateOfflineBillingProjectionSource(bound.SinkID, target, ids, bound, events)
	require.NoError(t, err)
	require.Equal(t, got, second)
	ids[0], events[0].RequestID = "changed-id", "changed-event"
	require.Equal(t, "fixture-b", got.requestIDs[0])
	require.Equal(t, "fixture-b", got.rows[0].RequestID)
	formatted := fmt.Sprintf("%+v %#v", got, got)
	for _, private := range []string{bound.SinkID, cfg.Namespace, bound.DestinationHash, "fixture-b", privateFingerprint} {
		require.NotContains(t, formatted, private)
	}
}

func TestOfflineProjectionVerificationSourceRejectsChangedTargetAndSink(t *testing.T) {
	cfg, target, bound, ids, events := projectionVerificationSourceFixture(t)
	assertRefusal := func(sinkID string, expected billingprojection.ClickHouseTarget, stored BillingProjectionSink) {
		t.Helper()
		got, err := validateOfflineBillingProjectionSource(sinkID, expected, ids, stored, events)
		require.ErrorIs(t, err, errBillingProjectionVerificationSource)
		require.Equal(t, offlineBillingProjectionSourceSample{}, got)
	}
	assertRefusal("another-sink", target, bound)
	assertRefusal(bound.SinkID, target, BillingProjectionSink{})
	assertRefusal(bound.SinkID, billingprojection.ClickHouseTarget{}, bound)
	badRow := bound
	badRow.DestinationHash = strings.Repeat("a", 64)
	assertRefusal(bound.SinkID, target, badRow)
	for _, edit := range []func(*billingprojection.Config){
		func(c *billingprojection.Config) { c.Endpoint += "/" },
		func(c *billingprojection.Config) { c.Database = "elsewhere" },
		func(c *billingprojection.Config) { c.Table = "other_table" },
		func(c *billingprojection.Config) { c.Namespace = "other_namespace" },
	} {
		changed := cfg
		edit(&changed)
		rebound, err := billingprojection.CanonicalClickHouseTarget(changed)
		require.NoError(t, err)
		assertRefusal(bound.SinkID, rebound, bound)
	}
}

func TestOfflineProjectionVerificationSourceRejectsMalformedAndNonExactCohort(t *testing.T) {
	cases := []struct {
		name string
		edit func([]string, []BillingProjectionEvent) ([]string, []BillingProjectionEvent)
	}{
		{"empty", func(ids []string, rows []BillingProjectionEvent) ([]string, []BillingProjectionEvent) {
			return nil, nil
		}},
		{"over_limit", func(ids []string, rows []BillingProjectionEvent) ([]string, []BillingProjectionEvent) {
			return make([]string, 129), make([]BillingProjectionEvent, 129)
		}},
		{"duplicate_selection", func(ids []string, rows []BillingProjectionEvent) ([]string, []BillingProjectionEvent) {
			ids[1] = ids[0]
			return ids, rows
		}},
		{"invalid_selection", func(ids []string, rows []BillingProjectionEvent) ([]string, []BillingProjectionEvent) {
			ids[1], rows[1].RequestID = "invalid selector", "invalid selector"
			rows[1].PayloadHash = billingProjectionHash(rows[1])
			return ids, rows
		}},
		{"missing_row", func(ids []string, rows []BillingProjectionEvent) ([]string, []BillingProjectionEvent) {
			return ids, rows[:1]
		}},
		{"extra_row", func(ids []string, rows []BillingProjectionEvent) ([]string, []BillingProjectionEvent) {
			return ids, append(rows, rows[0])
		}},
		{"duplicate_row_hides_missing", func(ids []string, rows []BillingProjectionEvent) ([]string, []BillingProjectionEvent) {
			rows[1] = rows[0]
			return ids, rows
		}},
		{"colliding_request_id_different_payload", func(ids []string, rows []BillingProjectionEvent) ([]string, []BillingProjectionEvent) {
			rows[1].RequestID = rows[0].RequestID
			rows[1].PayloadHash = billingProjectionHash(rows[1])
			return ids, rows
		}},
		{"same_count_wrong_membership", func(ids []string, rows []BillingProjectionEvent) ([]string, []BillingProjectionEvent) {
			rows[1].RequestID = "other"
			rows[1].PayloadHash = billingProjectionHash(rows[1])
			return ids, rows
		}},
		{"stale_private_hash", func(ids []string, rows []BillingProjectionEvent) ([]string, []BillingProjectionEvent) {
			rows[1].TokenID++
			return ids, rows
		}},
		{"oversized_actual_quota", func(ids []string, rows []BillingProjectionEvent) ([]string, []BillingProjectionEvent) {
			rows[1].ActualQuota = int64(common.MaxQuota) + 1
			rows[1].PayloadHash = billingProjectionHash(rows[1])
			return ids, rows
		}},
		{"invalid_pg_source", func(ids []string, rows []BillingProjectionEvent) ([]string, []BillingProjectionEvent) {
			rows[1].Source = "unknown"
			rows[1].PayloadHash = billingProjectionHash(rows[1])
			return ids, rows
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, target, bound, ids, events := projectionVerificationSourceFixture(t)
			ids, events = tc.edit(ids, events)
			got, err := validateOfflineBillingProjectionSource(bound.SinkID, target, ids, bound, events)
			require.ErrorIs(t, err, errBillingProjectionVerificationSource)
			require.Equal(t, offlineBillingProjectionSourceSample{}, got)
		})
	}
}
