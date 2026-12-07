package model

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type admissionAggregatePGRow struct {
	requestID, userID, source, state, preConsumed, sourceHeld any
}

func admissionAggregatePGOwnerRow(owner BillingFinalization) admissionAggregatePGRow {
	return admissionAggregatePGRow{owner.RequestID, owner.UserID, owner.Source, owner.State, owner.PreConsumed, owner.SourceHeld}
}

// A separately supplied empty loopback database deliberately permits malformed
// nullable/duplicate rows. No service wallet, owner history or live schema is
// modified to manufacture the differential inputs.
func admissionAggregatePGFixture(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("TEST_ACCOUNT_ADMISSION_AGGREGATE_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires empty TEST_ACCOUNT_ADMISSION_AGGREGATE_POSTGRES_DSN on loopback PG18.6/18.7")
	}
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	require.True(t, net.ParseIP(parsed.Hostname()).IsLoopback())
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	var version string
	require.NoError(t, db.Raw("SHOW server_version_num").Row().Scan(&version))
	require.Contains(t, []string{"180006", "180007"}, version)
	var empty, owned bool
	require.NoError(t, db.Raw(`SELECT NOT EXISTS (SELECT 1 FROM pg_catalog.pg_class c
 JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public'),
 (SELECT datdba=(SELECT oid FROM pg_catalog.pg_roles WHERE rolname=current_user)
 FROM pg_catalog.pg_database WHERE datname=current_database())`).Row().Scan(&empty, &owned))
	require.True(t, empty, "refuse a populated aggregate regression fixture")
	require.True(t, owned, "require the supplied disposable database's owner")
	require.NoError(t, db.Exec(`CREATE TABLE public.billing_finalizations (
 request_id text, user_id bigint, source text, state text, pre_consumed bigint, source_held bigint)`).Error)
	t.Cleanup(func() { require.NoError(t, db.Exec("DROP TABLE public.billing_finalizations").Error) })
	return db
}

// Use the existing Go observer for row predicates, identity, duplicate detection
// and conservative amounts. Give only this reference's validation pass enough
// headroom to inspect the entire bounded set: malformed data now deliberately
// precedes limit errors. The real policy is applied after that pass.
func admissionAggregatePGReference(t *testing.T, tx *gorm.DB, owner BillingFinalization, policy BillingAccountAdmissionPolicy) error {
	t.Helper()
	rows, err := tx.Raw(billingAccountAdmissionOutstandingSQL, policy.UserID, policy.MaxPending+1).Rows()
	if err != nil {
		return ErrBillingAccountAdmissionUnavailable
	}
	defer rows.Close()
	validationPolicy := policy
	validationPolicy.MaxPending = policy.MaxPending + 1
	validationPolicy.MaxReservedQuota = math.MaxInt64
	evaluation := billingAccountAdmissionEvaluation{
		policy: validationPolicy,
		current: billingAccountOutstandingHold{RequestID: owner.RequestID, UserID: owner.UserID, Source: owner.Source,
			State: owner.State, PreConsumed: int64(owner.PreConsumed), SourceHeld: int64(owner.SourceHeld)},
		seen: make(map[string]struct{}),
	}
	for rows.Next() {
		var hold billingAccountOutstandingHold
		if err := rows.Scan(&hold.RequestID, &hold.UserID, &hold.Source, &hold.State, &hold.PreConsumed, &hold.SourceHeld); err != nil {
			return ErrBillingAccountAdmissionUnavailable
		}
		if err := evaluation.observe(hold); err != nil {
			return err
		}
	}
	if rows.Err() != nil || rows.Close() != nil || !evaluation.seenCurrent {
		return ErrBillingAccountAdmissionUnavailable
	}
	if len(evaluation.seen) > policy.MaxPending || evaluation.reserved > policy.MaxReservedQuota {
		return ErrBillingAccountAdmissionLimit
	}
	return nil
}

func admissionAggregatePGCheck(t *testing.T, db *gorm.DB, owner BillingFinalization, policy BillingAccountAdmissionPolicy, rows []admissionAggregatePGRow, want error) {
	t.Helper()
	tx := db.WithContext(t.Context()).Begin()
	require.NoError(t, tx.Error)
	defer func() { require.NoError(t, tx.Rollback().Error) }()
	// Insert one bounded statement so the 4097-row arithmetic case also covers
	// the actual PostgreSQL executor without thousands of fixture round trips.
	if len(rows) != 0 {
		placeholders := make([]string, len(rows))
		arguments := make([]any, 0, 6*len(rows))
		for i, row := range rows {
			placeholders[i] = "(?,?,?,?,?,?)"
			arguments = append(arguments, row.requestID, row.userID, row.source, row.state, row.preConsumed, row.sourceHeld)
		}
		require.NoError(t, tx.Exec("INSERT INTO public.billing_finalizations VALUES "+strings.Join(placeholders, ","), arguments...).Error)
	}
	got := checkBillingAccountAdmissionOutstandingTx(tx, owner, policy)
	reference := admissionAggregatePGReference(t, tx, owner, policy)
	if want == nil {
		require.NoError(t, got)
		require.NoError(t, reference)
	} else {
		require.ErrorIs(t, got, want)
		require.ErrorIs(t, reference, want)
	}
}

func TestBillingAccountAdmissionOutstandingPostgresDifferential(t *testing.T) {
	db := admissionAggregatePGFixture(t)
	owner := billingAdmissionSourceOwner()
	owner.RequestID = "a_owner"
	current := admissionAggregatePGOwnerRow(owner)
	policy := ordinaryAdmissionPolicy()
	policy.MaxPending, policy.MaxReservedQuota = 8, 100
	unavailable, limited := ErrBillingAccountAdmissionUnavailable, ErrBillingAccountAdmissionLimit

	t.Run("boundaries", func(t *testing.T) {
		cases := []struct {
			name string
			rows []admissionAggregatePGRow
			want error
		}{
			{"one current", []admissionAggregatePGRow{current}, nil},
			{"empty", nil, unavailable},
			{"missing current", []admissionAggregatePGRow{{"b_peer", 7, "wallet", BillingHeld, 1, 1}}, unavailable},
			{"duplicate current", []admissionAggregatePGRow{current, current}, unavailable},
			{"duplicate peer", []admissionAggregatePGRow{current, {"b_peer", 7, "wallet", BillingHeld, 1, 1}, {"b_peer", 7, "wallet", BillingHeld, 2, 2}}, unavailable},
			{"zero amount still pending", []admissionAggregatePGRow{current, {"b_zero", 7, "wallet", BillingHeld, 0, 0}}, nil},
			{"all live states", []admissionAggregatePGRow{current, {"b_unknown", 7, "wallet", BillingDeliveryUnknown, 0, 0}, {"c_review", 7, "wallet", BillingSettlementReview, 0, 0}, {"d_ready", 7, "wallet", BillingRefundReady, 0, 0}, {"e_review", 7, "wallet", BillingRefundReview, 0, 0}}, nil},
			{"terminal history excluded", []admissionAggregatePGRow{current, {nil, 7, nil, BillingSettled, nil, nil}, {nil, 7, nil, BillingRefunded, nil, nil}}, nil},
			{"foreign account excluded", []admissionAggregatePGRow{current, {"other", 8, "wallet", BillingHeld, math.MaxInt64, 0}}, nil},
			{"current state mismatch", []admissionAggregatePGRow{{owner.RequestID, 7, "wallet", BillingDeliveryUnknown, 9, 8}}, unavailable},
			{"current amount mismatch", []admissionAggregatePGRow{{owner.RequestID, 7, "wallet", BillingHeld, 9, 7}}, unavailable},
			{"current user mismatch", []admissionAggregatePGRow{{owner.RequestID, 8, "wallet", BillingHeld, 9, 8}}, unavailable},
			{"current user null", []admissionAggregatePGRow{{owner.RequestID, nil, "wallet", BillingHeld, 9, 8}}, unavailable},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) { admissionAggregatePGCheck(t, db, owner, policy, tc.rows, tc.want) })
		}
	})

	t.Run("malformed fields including NULL state", func(t *testing.T) {
		for name, value := range map[string]admissionAggregatePGRow{
			"null id":               {nil, 7, "wallet", BillingHeld, 1, 1},
			"empty id":              {"", 7, "wallet", BillingHeld, 1, 1},
			"null source":           {"b_peer", 7, nil, BillingHeld, 1, 1},
			"subscription":          {"b_peer", 7, "subscription", BillingHeld, 1, 1},
			"null state":            {"b_peer", 7, "wallet", nil, 1, 1},
			"unknown state":         {"b_peer", 7, "wallet", "future_state", 1, 1},
			"legacy state":          {"b_peer", 7, "wallet", BillingRefundPending, 1, 1},
			"null preconsumed":      {"b_peer", 7, "wallet", BillingHeld, nil, 1},
			"null held":             {"b_peer", 7, "wallet", BillingHeld, 1, nil},
			"negative preconsumed":  {"b_peer", 7, "wallet", BillingHeld, -1, 1},
			"negative held":         {"b_peer", 7, "wallet", BillingHeld, 1, -1},
			"oversized preconsumed": {"b_peer", 7, "wallet", BillingHeld, int64(common.MaxQuota) + 1, 1},
			"oversized held":        {"b_peer", 7, "wallet", BillingHeld, 1, int64(common.MaxQuota) + 1},
			"minimum bigint":        {"b_peer", 7, "wallet", BillingHeld, int64(math.MinInt64), 0},
			"maximum bigint":        {"b_peer", 7, "wallet", BillingHeld, 0, int64(math.MaxInt64)},
		} {
			t.Run(name, func(t *testing.T) {
				admissionAggregatePGCheck(t, db, owner, policy, []admissionAggregatePGRow{current, value}, unavailable)
			})
		}
	})

	t.Run("exact UTF8 bytes and Go TrimSpace", func(t *testing.T) {
		for _, tc := range []struct {
			id   string
			want error
		}{
			{strings.Repeat("x", 64), nil}, {strings.Repeat("x", 65), unavailable},
			{strings.Repeat("界", 21) + "x", nil}, {strings.Repeat("界", 22), unavailable},
			{strings.Repeat("🙂", 16), nil}, {strings.Repeat("🙂", 17), unavailable},
			{"\u200Bpeer\u200B", nil}, {"\uFEFFpeer\uFEFF", nil},
		} {
			t.Run(fmt.Sprintf("%q", tc.id), func(t *testing.T) {
				admissionAggregatePGCheck(t, db, owner, policy, []admissionAggregatePGRow{current, {tc.id, 7, "wallet", BillingHeld, 1, 1}}, tc.want)
			})
		}
		for _, space := range "\t\n\v\f\r \u0085\u00A0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200A\u2028\u2029\u202F\u205F\u3000" {
			for _, tc := range []struct {
				id   string
				want error
			}{{string(space) + "peer", unavailable}, {"peer" + string(space), unavailable}, {"pe" + string(space) + "er", nil}} {
				t.Run(fmt.Sprintf("%q", tc.id), func(t *testing.T) {
					admissionAggregatePGCheck(t, db, owner, policy, []admissionAggregatePGRow{current, {tc.id, 7, "wallet", BillingHeld, 1, 1}}, tc.want)
				})
			}
		}
	})

	t.Run("quota count and full bounded invalid priority", func(t *testing.T) {
		p := policy
		p.MaxPending, p.MaxReservedQuota = 2, 16
		admissionAggregatePGCheck(t, db, owner, p, []admissionAggregatePGRow{current, {"b_peer", 7, "wallet", BillingHeld, 2, 7}}, nil)
		admissionAggregatePGCheck(t, db, owner, p, []admissionAggregatePGRow{current, {"b_peer", 7, "wallet", BillingHeld, 8, 2}}, limited)
		admissionAggregatePGCheck(t, db, owner, p, []admissionAggregatePGRow{current, {"b_peer", 7, "wallet", BillingHeld, 0, 0}, {"c_zero", 7, "wallet", BillingHeld, 0, 0}}, limited)
		// Both exceed the amount cap before the malformed final bounded row.
		for _, badState := range []any{nil, "future_state"} {
			admissionAggregatePGCheck(t, db, owner, p, []admissionAggregatePGRow{current, {"b_over", 7, "wallet", BillingHeld, 20, 20}, {"z_bad", 7, "wallet", badState, 1, 1}}, unavailable)
		}
		truncatedOwner := owner
		truncatedOwner.RequestID = "z_owner"
		admissionAggregatePGCheck(t, db, truncatedOwner, p, []admissionAggregatePGRow{
			admissionAggregatePGOwnerRow(truncatedOwner), {"b_1", 7, "wallet", BillingHeld, 0, 0},
			{"b_2", 7, "wallet", BillingHeld, 0, 0}, {"b_3", 7, "wallet", BillingHeld, 0, 0},
		}, unavailable)
		p.MaxPending, p.MaxReservedQuota = billingAccountAdmissionMaxPending, int64(common.MaxQuota)
		rows := []admissionAggregatePGRow{current}
		for i := 1; i < p.MaxPending+1; i++ {
			rows = append(rows, admissionAggregatePGRow{fmt.Sprintf("b_%04d", i), 7, "wallet", BillingHeld, 0, 0})
		}
		admissionAggregatePGCheck(t, db, owner, p, rows[:p.MaxPending], nil)
		admissionAggregatePGCheck(t, db, owner, p, rows, limited)
		rows[len(rows)-1].state = nil
		admissionAggregatePGCheck(t, db, owner, p, rows, unavailable)
		for i := 1; i < len(rows); i++ {
			rows[i].state, rows[i].preConsumed, rows[i].sourceHeld = BillingHeld, common.MaxQuota, common.MaxQuota
		}
		admissionAggregatePGCheck(t, db, owner, p, rows, limited)
	})

	t.Run("policy prefix remains exact inside absolute ceiling", func(t *testing.T) {
		p := policy
		p.MaxPending, p.MaxReservedQuota = 2, int64(common.MaxQuota)
		rows := []admissionAggregatePGRow{current}
		for i := 1; i < billingAccountAdmissionMaxPending+3; i++ {
			rows = append(rows, admissionAggregatePGRow{fmt.Sprintf("b_%05d", i), 7, "wallet", BillingHeld, 0, 0})
		}
		// Malformed rows outside this policy's original max_pending+1 prefix
		// must not become visible just because the absolute ceiling is larger.
		rows[3].state = nil
		admissionAggregatePGCheck(t, db, owner, p, rows, limited)
		rows[2].state = nil
		admissionAggregatePGCheck(t, db, owner, p, rows, unavailable)
		rows[2].state, rows[3].state = BillingHeld, BillingHeld
		p.MaxPending = billingAccountAdmissionMaxPending
		rows[billingAccountAdmissionMaxPending+1].state = nil
		admissionAggregatePGCheck(t, db, owner, p, rows, limited)
		rows[billingAccountAdmissionMaxPending].state = nil
		admissionAggregatePGCheck(t, db, owner, p, rows, unavailable)
	})

	t.Run("non deterministic collation cannot hide or merge owners", func(t *testing.T) {
		require.NoError(t, db.Exec(`CREATE COLLATION public.admission_aggregate_ci (provider=icu,locale='und-u-ks-level2',deterministic=false)`).Error)
		defer func() { require.NoError(t, db.Exec("DROP COLLATION public.admission_aggregate_ci").Error) }()
		for _, column := range []string{"request_id", "source", "state"} {
			require.NoError(t, db.Exec("ALTER TABLE public.billing_finalizations ALTER COLUMN "+column+" TYPE text COLLATE public.admission_aggregate_ci").Error)
		}
		defer func() {
			for _, column := range []string{"request_id", "source", "state"} {
				require.NoError(t, db.Exec("ALTER TABLE public.billing_finalizations ALTER COLUMN "+column+` TYPE text COLLATE pg_catalog."C"`).Error)
			}
		}()
		admissionAggregatePGCheck(t, db, owner, policy, []admissionAggregatePGRow{current, {"A_OWNER", 7, "wallet", BillingHeld, 1, 1}, {"é", 7, "wallet", BillingHeld, 1, 1}, {"e\u0301", 7, "wallet", BillingHeld, 1, 1}}, nil)
		admissionAggregatePGCheck(t, db, owner, policy, []admissionAggregatePGRow{{"A_OWNER", 7, "wallet", BillingHeld, 9, 8}}, unavailable)
		for _, state := range []string{"Settled", "REFUNDED", "HELD_V2"} {
			admissionAggregatePGCheck(t, db, owner, policy, []admissionAggregatePGRow{current, {"b_peer", 7, "wallet", state, 1, 1}}, unavailable)
		}
		admissionAggregatePGCheck(t, db, owner, policy, []admissionAggregatePGRow{current, {"b_peer", 7, "Wallet", BillingHeld, 1, 1}}, unavailable)
		t.Run("ambiguous ordering ties over cap still refuse", func(t *testing.T) {
			p := policy
			p.MaxPending = 1
			tx := db.WithContext(t.Context()).Begin()
			require.NoError(t, tx.Error)
			defer func() { require.NoError(t, tx.Rollback().Error) }()
			require.NoError(t, tx.Exec(`INSERT INTO public.billing_finalizations VALUES
 ('a_owner',7,'wallet','held_v2',9,8),('A_OWNER',7,'wallet','held_v2',1,1),('a_OWNER',7,'wallet','held_v2',1,1)`).Error)
			// The intentionally non-unique fixture can choose different ties
			// under either query. Either missing-current or cap refusal is
			// correct; neither arbitrary prefix may admit this request.
			for _, err := range []error{checkBillingAccountAdmissionOutstandingTx(tx, owner, p),
				admissionAggregatePGReference(t, tx, owner, p)} {
				require.True(t, errors.Is(err, unavailable) || errors.Is(err, limited), "unexpected admission result: %v", err)
			}
		})
	})

	t.Run("deterministic randomized difference", func(t *testing.T) {
		rng := rand.New(rand.NewPCG(0x20261207, 0x600))
		states := []any{BillingHeld, BillingDeliveryUnknown, BillingSettlementReview, BillingRefundReady, BillingRefundReview, BillingSettled, BillingRefunded, nil, "unknown"}
		amounts := []any{0, 1, 7, 10, common.MaxQuota, -1, int64(common.MaxQuota) + 1, nil}
		for sample := range 160 {
			p := policy
			p.MaxPending = 1 + rng.IntN(8)
			p.MaxReservedQuota = int64(9 + rng.IntN(80))
			rows := []admissionAggregatePGRow{current}
			for i := range rng.IntN(12) {
				id := any(fmt.Sprintf("b_%02d", i))
				if rng.IntN(8) == 0 {
					id = []any{owner.RequestID, " b", "b\u200B", nil}[rng.IntN(4)]
				}
				row := admissionAggregatePGRow{id, 7, "wallet", states[rng.IntN(len(states))], amounts[rng.IntN(len(amounts))], amounts[rng.IntN(len(amounts))]}
				if rng.IntN(4) == 0 {
					row.source = []any{"Wallet", "subscription", nil}[rng.IntN(3)]
				}
				rows = append(rows, row)
			}
			t.Run(fmt.Sprintf("sample_%03d", sample), func(t *testing.T) {
				tx := db.WithContext(t.Context()).Begin()
				require.NoError(t, tx.Error)
				defer func() { require.NoError(t, tx.Rollback().Error) }()
				for _, row := range rows {
					require.NoError(t, tx.Exec("INSERT INTO public.billing_finalizations VALUES (?,?,?,?,?,?)", row.requestID, row.userID, row.source, row.state, row.preConsumed, row.sourceHeld).Error)
				}
				want := admissionAggregatePGReference(t, tx, owner, p)
				got := checkBillingAccountAdmissionOutstandingTx(tx, owner, p)
				require.True(t, errors.Is(got, want), "sample=%d policy=%+v rows=%+v Go reference=%v SQL=%v", sample, p, rows, want, got)
			})
		}
	})

	t.Run("cancel and missing relation fail closed", func(t *testing.T) {
		tx := db.WithContext(t.Context()).Begin()
		require.NoError(t, tx.Error)
		defer func() { require.NoError(t, tx.Rollback().Error) }()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		require.ErrorIs(t, checkBillingAccountAdmissionOutstandingTx(tx.WithContext(ctx), owner, policy), unavailable)
		require.NoError(t, tx.Exec("ALTER TABLE public.billing_finalizations RENAME TO aggregate_missing_relation").Error)
		require.ErrorIs(t, checkBillingAccountAdmissionOutstandingTx(tx, owner, policy), unavailable)
	})
}
