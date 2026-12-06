package model

import (
	"crypto/sha256"
	"errors"

	"github.com/QuantumNous/new-api/common"
)

// This file is a pure transition model, NOT an executable billing API. There
// are deliberately no database, network, timer, wallet, or Key writes here.
// All functions are private and have no runtime callers. The sealed v1 schema
// must remain sealed; passing a plan does not prove upstream usage or a commit.
var errBillingLaneV1Plan = errors.New("invalid or incompatible sealed lane transition")

type billingLaneV1Grant struct {
	Binding        billingLaneV1Binding `gorm:"embedded"`
	PaidBudget     int
	KeyBudget      int
	PaidAvailable  int
	KeyAvailable   int
	Held           int
	Spent          int
	PaidReturned   int
	KeyReturned    int
	OpenRequests   int
	Phase          string
	LeaseExpiresAt int64
}

func (g billingLaneV1Grant) valid() bool {
	if !g.Binding.valid() || g.PaidBudget <= 0 || g.KeyBudget <= 0 || g.LeaseExpiresAt <= 0 {
		return false
	}
	for _, n := range []int{g.PaidBudget, g.KeyBudget, g.PaidAvailable, g.KeyAvailable, g.Held, g.Spent, g.PaidReturned, g.KeyReturned, g.OpenRequests} {
		if n < 0 || n > common.MaxQuota {
			return false
		}
	}
	if int64(g.PaidAvailable)+int64(g.Held)+int64(g.Spent)+int64(g.PaidReturned) != int64(g.PaidBudget) ||
		int64(g.KeyAvailable)+int64(g.Held)+int64(g.Spent)+int64(g.KeyReturned) != int64(g.KeyBudget) ||
		g.OpenRequests > g.Held || (g.OpenRequests == 0) != (g.Held == 0) {
		return false
	}
	switch g.Phase {
	case "open", "stopped":
		return g.PaidReturned == 0 && g.KeyReturned == 0
	case "drained":
		return g.Held == 0 && g.OpenRequests == 0 && g.PaidAvailable == 0 && g.KeyAvailable == 0
	}
	return false
}

func (g billingLaneV1Grant) liveAt(databaseNow int64) bool {
	return g.valid() && g.Phase == "open" && databaseNow > 0 && databaseNow < g.LeaseExpiresAt
}

// reserve is legal only for a caller-proven fresh, globally unique owner and a
// certified immutable quote. This model does not perform or prove that claim.
// In a future adapter the INSERT of BillingFinalization and resulting grant
// delta MUST commit atomically; a committed replay never repeats this method.
func planBillingLaneV1Reserve(g billingLaneV1Grant, r billingLaneV1Owner, databaseNow int64) (billingLaneV1Grant, error) {
	if !billingLaneV1ID.MatchString(r.RequestID) || !g.liveAt(databaseNow) || !r.matches(g.Binding) || r.State != "lane_held_v1" ||
		g.PaidAvailable < r.SourceHeld || g.KeyAvailable < r.SourceHeld {
		return g, errBillingLaneV1Plan
	}
	next := g
	next.PaidAvailable -= r.SourceHeld
	next.KeyAvailable -= r.SourceHeld
	next.Held += r.SourceHeld
	next.OpenRequests++
	if !next.valid() {
		return g, errBillingLaneV1Plan
	}
	return next, nil
}

type billingLaneV1Action string

const (
	laneV1Dispatch billingLaneV1Action = "dispatch"
	laneV1Unknown  billingLaneV1Action = "unknown"
	laneV1Observe  billingLaneV1Action = "observe"
	laneV1Settle   billingLaneV1Action = "settle"
	laneV1Refund   billingLaneV1Action = "never_dispatched_refund"
)

// Event identity must be derived from locked, persisted original ownership,
// never from a client header or current Key/config. Actual is an input to this
// model only; a production adapter must first certify final usage using the
// frozen quote. A positive number or HTTP 200 is not that certification.
type billingLaneV1Event struct {
	Action      billingLaneV1Action
	RequestID   string
	Binding     billingLaneV1Binding
	QuoteDigest [sha256.Size]byte
	Actual      int
	DatabaseNow int64
}

type billingLaneV1Plan struct {
	Owner   billingLaneV1Owner
	Grant   billingLaneV1Grant
	Changed bool
	// DispatchRecorded means an initial one-way transition is planned. It is
	// NOT permission to send. Only an ACK of that fresh transaction permits
	// one send; an ambiguous COMMIT or a prior persisted dispatch never does.
	DispatchRecorded bool
}

func planBillingLaneV1Event(g billingLaneV1Grant, r billingLaneV1Owner, e billingLaneV1Event) (billingLaneV1Plan, error) {
	unchanged := billingLaneV1Plan{Owner: r, Grant: g}
	if !billingLaneV1ID.MatchString(r.RequestID) || !g.valid() || !r.matches(g.Binding) || !r.matches(e.Binding) || r.RequestID != e.RequestID ||
		sha256.Sum256(r.Quote) != e.QuoteDigest || e.Actual < 0 || e.Actual > common.MaxQuota ||
		(e.Action != laneV1Observe && e.Actual != 0) {
		return unchanged, errBillingLaneV1Plan
	}
	if r.State != "lane_settled_v1" && r.State != "lane_refunded_v1" && (g.Held < r.SourceHeld || g.OpenRequests < 1) {
		return unchanged, errBillingLaneV1Plan
	}
	p := unchanged
	switch e.Action {
	case laneV1Dispatch:
		if r.State == "lane_dispatched_v1" || r.State == "lane_unknown_v1" || r.State == "lane_observed_v1" ||
			r.State == "lane_review_v1" || r.State == "lane_settled_v1" {
			return unchanged, nil // replay never grants another dispatch
		}
		if r.State != "lane_held_v1" || !g.liveAt(e.DatabaseNow) {
			return unchanged, errBillingLaneV1Plan
		}
		p.Owner.State, p.DispatchRecorded = "lane_dispatched_v1", true
	case laneV1Unknown:
		if r.State == "lane_unknown_v1" {
			return unchanged, nil
		}
		if r.State != "lane_dispatched_v1" {
			return unchanged, errBillingLaneV1Plan
		}
		p.Owner.State = "lane_unknown_v1"
	case laneV1Observe:
		if r.State == "lane_observed_v1" || r.State == "lane_review_v1" || r.State == "lane_settled_v1" {
			if r.ActualQuota == e.Actual {
				return unchanged, nil
			}
			return unchanged, errBillingLaneV1Plan
		}
		if r.State != "lane_dispatched_v1" && r.State != "lane_unknown_v1" {
			return unchanged, errBillingLaneV1Plan
		}
		p.Owner.ActualQuota = e.Actual
		p.Owner.State = "lane_observed_v1"
		if e.Actual > r.SourceHeld {
			p.Owner.State = "lane_review_v1" // no root-wallet fallback or new debit
		}
	case laneV1Settle:
		if r.State == "lane_settled_v1" {
			return unchanged, nil
		}
		if r.State != "lane_observed_v1" {
			return unchanged, errBillingLaneV1Plan
		}
		if err := p.closeHold(r.ActualQuota); err != nil {
			return unchanged, err
		}
		p.Owner.State = "lane_settled_v1"
	case laneV1Refund:
		if r.State == "lane_refunded_v1" {
			return unchanged, nil
		}
		if r.State != "lane_held_v1" {
			return unchanged, errBillingLaneV1Plan // expiry/cancel is not non-delivery proof
		}
		if err := p.closeHold(0); err != nil {
			return unchanged, err
		}
		p.Owner.State = "lane_refunded_v1"
	default:
		return unchanged, errBillingLaneV1Plan
	}
	if !p.Owner.matches(g.Binding) || !p.Grant.valid() {
		return unchanged, errBillingLaneV1Plan
	}
	p.Changed = true
	return p, nil
}

func (p *billingLaneV1Plan) closeHold(actual int) error {
	cap := p.Owner.SourceHeld
	if actual < 0 || actual > cap || p.Grant.Held < cap || p.Grant.OpenRequests < 1 {
		return errBillingLaneV1Plan
	}
	p.Grant.Held -= cap
	p.Grant.OpenRequests--
	p.Grant.Spent += actual
	p.Grant.PaidAvailable += cap - actual
	p.Grant.KeyAvailable += cap - actual
	return nil
}

// Stop only removes new reserve/dispatch authority. Existing known settlements
// and never-dispatched refunds may still drain; unknown holds cannot expire.
func planBillingLaneV1Stop(g billingLaneV1Grant) (billingLaneV1Grant, error) {
	if !g.valid() {
		return g, errBillingLaneV1Plan
	}
	if g.Phase == "open" {
		g.Phase = "stopped"
	}
	return g, nil
}

// A future persistence adapter must prove the locked grant exactly reconciles
// to all same-epoch request rows before drain. Zero counters alone are NOT that
// proof. This function merely computes conservation, without wallet credits,
// Key credits, deleting records, reopening a grant, or replacing its holder.
func planBillingLaneV1Drain(g billingLaneV1Grant) (billingLaneV1Grant, error) {
	if !g.valid() || (g.Phase != "stopped" && g.Phase != "drained") || g.Held != 0 || g.OpenRequests != 0 {
		return g, errBillingLaneV1Plan
	}
	if g.Phase == "drained" {
		return g, nil
	}
	next := g
	next.PaidReturned, next.KeyReturned = next.PaidAvailable, next.KeyAvailable
	next.PaidAvailable, next.KeyAvailable, next.Phase = 0, 0, "drained"
	if !next.valid() {
		return g, errBillingLaneV1Plan
	}
	return next, nil
}
