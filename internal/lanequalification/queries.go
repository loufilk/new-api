package lanequalification

// Numeric casts prevent overflow of corrupted bigint counters during inspection.
// IS NOT TRUE treats NULL as invalid rather than silently excluding it.
func checks(p string) []check {
	l, r, b, o, e := p+"enterprise_lanes", p+"enterprise_lane_requests", p+"billing_finalizations", p+"balance_ledger_operations", p+"balance_ledger"
	return []check{
		{"lanes", `SELECT count(*) FROM ` + l},
		{"requests", `SELECT count(*) FROM ` + r},
		{"undrained_lanes", `SELECT count(*) FROM ` + l + ` WHERE state IS DISTINCT FROM 'drained'`},
		{"invalid_lane_budget_or_identity", `SELECT count(*) FROM ` + l + ` WHERE (
		lane_id ~ '^[A-Za-z0-9_-]{1,64}$' AND epoch>0 AND lane_key=lane_id||':'||epoch::text AND user_id>0 AND token_id>0
		AND token_fingerprint ~ '^[a-fA-F0-9]{64}$'
		AND paid_budget BETWEEN 1 AND 9007199254740991 AND token_budget BETWEEN 1 AND 9007199254740991
		AND paid_available BETWEEN 0 AND paid_budget AND token_available BETWEEN 0 AND token_budget
		AND held BETWEEN 0 AND paid_budget AND spent BETWEEN 0 AND paid_budget
		AND paid_returned BETWEEN 0 AND paid_budget AND token_returned BETWEEN 0 AND token_budget
		AND open_requests BETWEEN 0 AND held AND (open_requests=0)=(held=0)
		AND paid_available::numeric+held+spent+paid_returned=paid_budget
		AND token_available::numeric+held+spent+token_returned=token_budget
		AND ((state IN ('open','stopped') AND paid_returned=0 AND token_returned=0)
		 OR (state='drained' AND paid_available=0 AND token_available=0 AND held=0 AND open_requests=0))) IS NOT TRUE`},
		{"overlapping_live_generations", `SELECT count(*) FROM (SELECT lane_id FROM ` + l + ` WHERE state IS DISTINCT FROM 'drained' GROUP BY lane_id HAVING count(*)>1) x`},
		{"unresolved_requests", `SELECT count(*) FROM ` + r + ` WHERE state IS NULL OR state NOT IN ('settled','refunded')`},
		{"request_binding_or_terminal_mismatch", `SELECT count(*) FROM ` + r + ` r LEFT JOIN ` + l + ` l ON l.lane_id=r.lane_id AND l.epoch=r.epoch WHERE (
		l.lane_key IS NOT NULL AND r.request_id ~ '^[A-Za-z0-9_-]{1,64}$'
		AND r.user_id=l.user_id AND r.token_id=l.token_id AND r.token_fingerprint=l.token_fingerprint
		AND r.held BETWEEN 1 AND 2147483647 AND r.actual BETWEEN 0 AND r.held
		AND ((r.state='settled' AND r.refund_proof='') OR (r.state='refunded' AND r.actual=0 AND r.refund_proof='dispatch_not_claimed'))) IS NOT TRUE`},
		{"lane_receipt_totals_mismatch", `SELECT count(*) FROM ` + l + ` l LEFT JOIN (
		SELECT lane_id,epoch, SUM(actual::numeric) FILTER (WHERE state='settled') spent,
		SUM(held::numeric) FILTER (WHERE state IS NULL OR state NOT IN ('settled','refunded')) held,
		count(*) FILTER (WHERE state IS NULL OR state NOT IN ('settled','refunded')) open_requests FROM ` + r + ` GROUP BY lane_id,epoch
		) r ON l.lane_id=r.lane_id AND l.epoch=r.epoch WHERE (l.spent=coalesce(r.spent,0) AND l.held=coalesce(r.held,0) AND l.open_requests=coalesce(r.open_requests,0)) IS NOT TRUE`},
		{"ordinary_owner_collision", `SELECT count(*) FROM ` + r + ` r JOIN ` + b + ` b ON b.request_id=r.request_id`},
		{"funding_receipt_mismatch", `SELECT count(*) FROM ` + l + ` l WHERE (SELECT count(*) FROM ` + o + ` o JOIN ` + e + ` e ON e.operation_id=o.id
		WHERE o.idempotency_key='enterprise_lane_fund:'||l.lane_key AND o.operation='debit' AND o.user_id=l.user_id
		AND e.user_id=l.user_id AND e.account='paid' AND e.delta=-l.paid_budget AND e.balance_before::numeric-e.balance_after=l.paid_budget
		AND e.total_before=o.total_before AND e.total_after=o.total_after AND o.total_before::numeric-o.total_after=l.paid_budget
		AND e.idempotency_key=o.idempotency_key AND e.reason='enterprise_lane_fund' AND e.reference_type='enterprise_lane_lab' AND e.reference_id=l.lane_key)=0
		OR (SELECT count(*) FROM ` + e + ` WHERE idempotency_key='enterprise_lane_fund:'||l.lane_key)<>1`},
		{"return_receipt_mismatch", `SELECT count(*) FROM ` + l + ` l WHERE
		(l.paid_returned=0 AND EXISTS(SELECT 1 FROM ` + e + ` WHERE idempotency_key='enterprise_lane_return:'||l.lane_key))
		OR (l.paid_returned>0 AND ((SELECT count(*) FROM ` + o + ` o JOIN ` + e + ` e ON e.operation_id=o.id
		WHERE o.idempotency_key='enterprise_lane_return:'||l.lane_key AND o.operation='credit' AND o.user_id=l.user_id
		AND e.user_id=l.user_id AND e.account='paid' AND e.delta=l.paid_returned AND e.balance_after::numeric-e.balance_before=l.paid_returned
		AND e.total_before=o.total_before AND e.total_after=o.total_after AND o.total_after::numeric-o.total_before=l.paid_returned
		AND e.idempotency_key=o.idempotency_key AND e.reason='enterprise_lane_return' AND e.reference_type='enterprise_lane_lab' AND e.reference_id=l.lane_key)=0
		OR (SELECT count(*) FROM ` + e + ` WHERE idempotency_key='enterprise_lane_return:'||l.lane_key)<>1))`},
	}
}

func projectionChecks(p string) []check {
	r, v := p+"enterprise_lane_requests", p+"enterprise_lane_usage_projections"
	return []check{
		{"pending_projections", `SELECT count(*) FROM ` + r + ` WHERE usage_projection_pending IS DISTINCT FROM FALSE`},
		{"projection_identity_or_amount_mismatch", `SELECT count(*) FROM ` + r + ` r FULL JOIN ` + v + ` p ON p.request_id=r.request_id WHERE (
		(r.request_id IS NOT NULL AND p.request_id IS NULL AND r.usage_channel_id=0 AND r.usage_prompt_tokens=0 AND r.usage_completion_tokens=0
		 AND r.usage_model='' AND r.usage_group='' AND r.usage_observed_at=0)
		OR (r.request_id IS NOT NULL AND p.request_id IS NOT NULL AND r.state='settled'
		AND p.lane_id=r.lane_id AND p.epoch=r.epoch AND p.user_id=r.user_id AND p.token_id=r.token_id AND p.actual=r.actual AND p.projected_at>0
		AND r.usage_channel_id>0 AND r.usage_observed_at>0 AND r.usage_prompt_tokens>=0 AND r.usage_completion_tokens>=0
		AND r.usage_prompt_tokens::numeric+r.usage_completion_tokens BETWEEN 1 AND 2147483647
		AND octet_length(r.usage_model) BETWEEN 1 AND 128 AND octet_length(r.usage_group) BETWEEN 1 AND 128
		AND p.usage_channel_id=r.usage_channel_id AND p.usage_prompt_tokens=r.usage_prompt_tokens AND p.usage_completion_tokens=r.usage_completion_tokens
		AND p.usage_model=r.usage_model AND p.usage_group=r.usage_group AND p.usage_observed_at=r.usage_observed_at)) IS NOT TRUE`},
	}
}

// Legacy keys are a reserved, literal namespace. In particular "_" must not
// become a LIKE wildcard, and ordinary keys containing these words elsewhere
// are not lane evidence. All column/alias inputs below are fixed source strings.
func legacyLaneOperationKey(column string) string {
	return column + ` ~ '^enterprise_lane_(fund|return):'`
}

func legacyLaneEntry(alias string) string {
	return `(` + alias + `.reference_type='enterprise_lane_lab' OR ` +
		alias + `.reason IN ('enterprise_lane_fund','enterprise_lane_return') OR ` +
		legacyLaneOperationKey(alias+`.idempotency_key`) + `)`
}

// A deleted/missing lane must not hide its financial residue. Check evidence
// from both directions: headers without rows, rows without headers, and extra
// rows attached to a lane header all block a clear result. These checks cannot
// reconstruct evidence whose identifying fields have all been erased.
func legacyReceiptChecks(p string) []check {
	l, o, e := p+"enterprise_lanes", p+"balance_ledger_operations", p+"balance_ledger"
	return []check{
		{"legacy_operation_binding_mismatch", `SELECT count(*) FROM ` + o + ` o WHERE
		(` + legacyLaneOperationKey("o.idempotency_key") + ` OR EXISTS (
		 SELECT 1 FROM ` + e + ` tagged WHERE tagged.operation_id=o.id AND ` + legacyLaneEntry("tagged") + `))
		AND ((SELECT count(*) FROM ` + e + ` linked WHERE linked.operation_id=o.id)<>1
		 OR NOT EXISTS (SELECT 1 FROM ` + l + ` l WHERE o.user_id=l.user_id AND (
		  (o.idempotency_key='enterprise_lane_fund:'||l.lane_key AND o.operation='debit'
		   AND o.total_before::numeric-o.total_after=l.paid_budget)
		  OR (o.idempotency_key='enterprise_lane_return:'||l.lane_key AND o.operation='credit'
		   AND l.paid_returned>0 AND o.total_after::numeric-o.total_before=l.paid_returned))))`},
		{"legacy_ledger_binding_mismatch", `SELECT count(*) FROM ` + e + ` e WHERE
		(` + legacyLaneEntry("e") + ` OR EXISTS (
		 SELECT 1 FROM ` + o + ` tagged WHERE tagged.id=e.operation_id AND ` + legacyLaneOperationKey("tagged.idempotency_key") + `))
		AND NOT EXISTS (SELECT 1 FROM ` + l + ` l JOIN ` + o + ` o ON o.id=e.operation_id
		 WHERE o.user_id=l.user_id AND e.user_id=l.user_id AND e.account='paid'
		 AND e.reference_type='enterprise_lane_lab' AND e.reference_id=l.lane_key
		 AND e.idempotency_key=o.idempotency_key AND e.total_before=o.total_before AND e.total_after=o.total_after
		 AND ((o.idempotency_key='enterprise_lane_fund:'||l.lane_key AND o.operation='debit'
		  AND e.reason='enterprise_lane_fund' AND e.delta=-l.paid_budget
		  AND e.balance_before::numeric-e.balance_after=l.paid_budget
		  AND o.total_before::numeric-o.total_after=l.paid_budget)
		 OR (o.idempotency_key='enterprise_lane_return:'||l.lane_key AND o.operation='credit'
		  AND l.paid_returned>0 AND e.reason='enterprise_lane_return' AND e.delta=l.paid_returned
		  AND e.balance_after::numeric-e.balance_before=l.paid_returned
		  AND o.total_after::numeric-o.total_before=l.paid_returned)))`},
	}
}

// Without lane tables ANY identified legacy financial evidence is unresolved,
// including operation-only records. Ordinary ledger records remain irrelevant.
// Only refer to relations proven present in the same metadata snapshot.
func absentLegacyReceiptChecks(p string, tables map[string]bool) []check {
	var out []check
	if tables["balance_ledger"] {
		predicate := legacyLaneEntry("e")
		if tables["balance_ledger_operations"] {
			predicate += ` OR EXISTS (SELECT 1 FROM ` + p + `balance_ledger_operations o
			 WHERE o.id=e.operation_id AND ` + legacyLaneOperationKey("o.idempotency_key") + `)`
		}
		out = append(out, check{"legacy_ledger_without_schema", `SELECT count(*) FROM ` + p + `balance_ledger e WHERE ` + predicate})
	}
	if tables["balance_ledger_operations"] {
		predicate := legacyLaneOperationKey("o.idempotency_key")
		if tables["balance_ledger"] {
			predicate += ` OR EXISTS (SELECT 1 FROM ` + p + `balance_ledger e
			 WHERE e.operation_id=o.id AND ` + legacyLaneEntry("e") + `)`
		}
		out = append(out, check{"legacy_operations_without_schema", `SELECT count(*) FROM ` + p + `balance_ledger_operations o WHERE ` + predicate})
	}
	return out
}
