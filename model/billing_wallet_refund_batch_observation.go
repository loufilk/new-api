package model

import (
	"context"
	"slices"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type billingWalletRefundBatchObservationKey struct{}

// BillingWalletRefundBatchRequestObservation allocates shared work to the
// original owners participating in it. Fractions are allocations, not a claim
// that PostgreSQL acquired a fraction of a row lock. SQL counts include GORM
// statements in the settlement/reconciliation body, excluding BEGIN/COMMIT
// and the independently committed intent.
type BillingWalletRefundBatchRequestObservation struct {
	RequestID         string  `json:"request_id"`
	WalletLockShare   float64 `json:"root_wallet_lock_share"`
	TokenLockShare    float64 `json:"root_token_lock_share"`
	SQLStatementShare float64 `json:"sql_statement_share"`
}

type BillingWalletRefundBatchObserved struct {
	SettlementCalls        int64                                        `json:"settlement_calls"`
	SQLStatements          int64                                        `json:"sql_statements"`
	WalletLockAcquisitions int64                                        `json:"root_wallet_lock_acquisitions"`
	TokenLockAcquisitions  int64                                        `json:"root_token_lock_acquisitions"`
	Requests               []BillingWalletRefundBatchRequestObservation `json:"requests"`
}

// BillingWalletRefundBatchObservation is opt-in diagnostic state. It never
// changes authority, retry decisions or settlement results.
type BillingWalletRefundBatchObservation struct {
	mu       sync.Mutex
	observed BillingWalletRefundBatchObserved
	requests map[string]BillingWalletRefundBatchRequestObservation
}

func WithBillingWalletRefundBatchObservation(ctx context.Context) (context.Context, *BillingWalletRefundBatchObservation) {
	o := &BillingWalletRefundBatchObservation{requests: make(map[string]BillingWalletRefundBatchRequestObservation)}
	return context.WithValue(ctx, billingWalletRefundBatchObservationKey{}, o), o
}

func (o *BillingWalletRefundBatchObservation) Snapshot() BillingWalletRefundBatchObserved {
	if o == nil {
		return BillingWalletRefundBatchObserved{}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	result := o.observed
	result.Requests = make([]BillingWalletRefundBatchRequestObservation, 0, len(o.requests))
	for _, request := range o.requests {
		result.Requests = append(result.Requests, request)
	}
	slices.SortFunc(result.Requests, func(a, b BillingWalletRefundBatchRequestObservation) int {
		if a.RequestID < b.RequestID {
			return -1
		}
		if a.RequestID > b.RequestID {
			return 1
		}
		return 0
	})
	return result
}

func billingWalletRefundBatchObserver(ctx context.Context) *BillingWalletRefundBatchObservation {
	o, _ := ctx.Value(billingWalletRefundBatchObservationKey{}).(*BillingWalletRefundBatchObservation)
	return o
}

func billingWalletRefundBatchObservedDB(ctx context.Context, ids []string) *gorm.DB {
	db := DB.WithContext(ctx)
	o := billingWalletRefundBatchObserver(ctx)
	if o == nil {
		return db
	}
	o.mu.Lock()
	o.observed.SettlementCalls++
	for _, id := range ids {
		request := o.requests[id]
		request.RequestID = id
		o.requests[id] = request
	}
	o.mu.Unlock()
	return db.Session(&gorm.Session{Logger: billingWalletRefundBatchLogger{Interface: db.Logger, observer: o, ids: ids}})
}

func (o *BillingWalletRefundBatchObservation) recordWallet(plans []*billingWalletRefundBatchPlan) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.observed.WalletLockAcquisitions++
	for _, plan := range plans {
		request := o.requests[plan.owner.RequestID]
		request.WalletLockShare += 1 / float64(len(plans))
		o.requests[plan.owner.RequestID] = request
	}
}

func (o *BillingWalletRefundBatchObservation) recordTokens(tokens []Token, plans []*billingWalletRefundBatchPlan) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.observed.TokenLockAcquisitions += int64(len(tokens))
	for _, token := range tokens {
		participants := 0
		for _, plan := range plans {
			if plan.owner.TokenID == token.Id {
				participants++
			}
		}
		for _, plan := range plans {
			if plan.owner.TokenID == token.Id {
				request := o.requests[plan.owner.RequestID]
				request.TokenLockShare += 1 / float64(participants)
				o.requests[plan.owner.RequestID] = request
			}
		}
	}
}

type billingWalletRefundBatchLogger struct {
	logger.Interface
	observer *BillingWalletRefundBatchObservation
	ids      []string
}

func (l billingWalletRefundBatchLogger) LogMode(level logger.LogLevel) logger.Interface {
	l.Interface = l.Interface.LogMode(level)
	return l
}

func (l billingWalletRefundBatchLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	l.observer.mu.Lock()
	l.observer.observed.SQLStatements++
	for _, id := range l.ids {
		request := l.observer.requests[id]
		request.SQLStatementShare += 1 / float64(len(l.ids))
		l.observer.requests[id] = request
	}
	l.observer.mu.Unlock()
	l.Interface.Trace(ctx, begin, fc, err)
}
