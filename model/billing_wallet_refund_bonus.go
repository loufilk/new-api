package model

import (
	"database/sql"
	"fmt"

	"gorm.io/gorm"
)

// Unlike ledgerPlanFunc this plan has no executable callback. It is created
// only by the fixed measured-wallet body after both original receipt checks.
type billingWalletRefundLedgerPlan struct {
	deltas []accountDelta
}

func applyMeasuredWalletRefundLedgerTx(tx *gorm.DB, user *User, entry LedgerEntry) (*LedgerResult, error) {
	if _, err := billingAccountAdmissionNativeTx(tx); err != nil {
		return nil, err
	}
	if entry.Reason != LedgerReasonBillingSettle || entry.ReferenceType != "relay" ||
		entry.RequestId == "" || entry.ReferenceId != entry.RequestId || entry.Delta <= 0 ||
		entry.IdempotencyKey != fmt.Sprintf("billing:settle_refund:%s:%d", entry.RequestId, entry.Delta) ||
		entry.bonusExpireLot != 0 || entry.bonusGrant != nil {
		return nil, ErrLedgerInvalidEntry
	}
	if err := validateCreditSharesEntry(entry, entry.CreditShares); err != nil {
		return nil, err
	}
	if sharesTotal(entry.CreditShares) != entry.Delta {
		return nil, ErrLedgerInvalidEntry
	}
	deltas, err := sharesToDeltas(entry.CreditShares)
	if err != nil {
		return nil, err
	}
	return applyLedgerToLockedUserPlanTx(tx, user, entry, entry.IdempotencyKey, ledgerOpCredit, nil,
		&billingWalletRefundLedgerPlan{deltas: deltas}, nil)
}

// Observe the exact default-model relations, their visibility and the complete
// empty source sets in ONE statement. A filtered view, RLS, inheritance or a
// shadow relation cannot prove emptiness. An existing but unusual account is
// ineligible, rather than being silently normalized into a default account.
// The user row is already locked by the fixed caller, as required by all bonus
// writers. The result is consumed immediately at the original maintenance
// point; it is never stored, returned as authority or carried across a write.
const measuredWalletRefundEmptyBonusSQL = `SELECT (
 (SELECT pg_catalog.count(*) = 3 AND pg_catalog.bool_and(
    c.relkind = 'r' AND c.relpersistence = 'p'
    AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity
    AND NOT pg_catalog.row_security_active(c.oid)
    AND c.oid = pg_catalog.to_regclass(c.relname::text)
    AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i
      WHERE i.inhparent = c.oid OR i.inhrelid = c.oid))
  FROM pg_catalog.pg_class c
  WHERE c.oid IN ('public.bonus_source_accounts'::pg_catalog.regclass,
    'public.bonus_source_states'::pg_catalog.regclass,
    'public.bonus_source_lots'::pg_catalog.regclass))
 AND (SELECT pg_catalog.count(*) = 1 AND pg_catalog.bool_and(
    a.user_id = $1 AND a.cutover_ledger_id >= 0 AND a.created_at >= 0)
  FROM (SELECT user_id, cutover_ledger_id, created_at
    FROM public.bonus_source_accounts WHERE user_id = $1 LIMIT 2) a)
 AND NOT EXISTS (SELECT 1 FROM public.bonus_source_states WHERE user_id = $1)
 AND NOT EXISTS (SELECT 1 FROM public.bonus_source_lots WHERE user_id = $1)
) IS TRUE`

func measuredWalletRefundEmptyBonusTx(tx *gorm.DB, user *User) (bool, error) {
	native, err := billingAccountAdmissionNativeTx(tx)
	if err != nil {
		return false, err
	}
	if user == nil || user.Id <= 0 {
		return false, ErrLedgerInvalidEntry
	}
	if err := validateBonusWallet(user); err != nil {
		return false, err
	}
	if user.QuotaBonus != 0 {
		return false, nil
	}
	args, err := billingAdmissionQueryArguments(tx, native, measuredWalletRefundEmptyBonusSQL, user.Id)
	if err != nil {
		return false, err
	}
	var empty sql.NullBool
	if err := native.QueryRowContext(tx.Statement.Context, measuredWalletRefundEmptyBonusSQL, args...).Scan(&empty); err != nil {
		return false, err
	}
	if !empty.Valid {
		return false, ErrBonusSourceInvariant
	}
	return empty.Bool, nil
}

func maintainMeasuredWalletRefundBonusTx(tx *gorm.DB, user *User, entry LedgerEntry) error {
	// A refund involving bonus principal needs its original allocations and
	// expiry semantics even if today's available bonus balance happens to be 0.
	for _, share := range entry.CreditShares {
		if share.Account == AccountBonus {
			return maintainLedgerBonusSourcesTx(tx, user, entry)
		}
	}
	empty, err := measuredWalletRefundEmptyBonusTx(tx, user)
	if err != nil {
		return err
	}
	if empty {
		return nil
	}
	return maintainLedgerBonusSourcesTx(tx, user, entry)
}
