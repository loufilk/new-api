package model

import (
	"errors"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

var walletLockSamplePermille = sync.OnceValue(func() uint64 {
	return parseWalletLockSamplePermille(os.Getenv("WALLET_LOCK_TIMING_SAMPLE_PERMILLE"))
})

func parseWalletLockSamplePermille(raw string) uint64 {
	rate, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 16)
	if err != nil || rate > 1000 {
		return 0
	}
	return rate
}

type walletLockTiming struct {
	operation                      string
	started, entered               time.Time
	lockQueryStarted, lockReturned time.Time
	lockAcquired                   bool
	callbackReturned               time.Time
}

type walletLockTimingReport struct {
	Operation                  string `json:"operation"`
	PoolAndBeginUS             *int64 `json:"pool_and_begin_us,omitempty"`
	WalletLockQueryUS          *int64 `json:"wallet_lock_query_us,omitempty"`
	AfterLockQueryToTxReturnUS *int64 `json:"after_lock_query_to_tx_return_us,omitempty"`
	TxReturnUS                 int64  `json:"tx_return_us"`
	CommitAcknowledged         bool   `json:"commit_acknowledged"`
	BeforeWalletQueryUS        *int64 `json:"before_wallet_query_us,omitempty"`
	TransactionCallbackUS      *int64 `json:"transaction_callback_us,omitempty"`
	CallbackToTxReturnUS       *int64 `json:"callback_to_tx_return_us,omitempty"`
}

func beginWalletLockTiming(db *gorm.DB, source, operation string) *walletLockTiming {
	if source != "wallet" {
		return nil
	}
	rate := walletLockSamplePermille()
	if rate == 0 || db == nil || db.Dialector.Name() != "postgres" || (rate < 1000 && rand.Uint64N(1000) >= rate) {
		return nil
	}
	// A savepoint return does not release the wallet row or acknowledge COMMIT.
	if _, nested := db.Statement.ConnPool.(gorm.TxCommitter); nested {
		return nil
	}
	return &walletLockTiming{operation: operation, started: time.Now()}
}

func (s *walletLockTiming) enterTransaction() {
	if s != nil {
		s.entered = time.Now()
	}
}

// leaveTransaction must run before GORM performs COMMIT/ROLLBACK. The trailing
// client-side duration includes driver work and the server acknowledgement, not
// an assertion that an unacknowledged commit was rolled back.
func (s *walletLockTiming) leaveTransaction() {
	if s != nil {
		s.callbackReturned = time.Now()
	}
}

func (s *walletLockTiming) lockFinancialUser(tx *gorm.DB, userID int) error {
	if s == nil {
		return LockFinancialUserTx(tx, userID)
	}
	s.lockQueryStarted = time.Now()
	err := LockFinancialUserTx(tx, userID)
	s.lockReturned = time.Now()
	s.lockAcquired = err == nil
	return err
}

// The fixed measured-wallet body needs this same freshly locked row as its
// ledger input. Loading it here replaces two adjacent SELECTs, preserving the
// ordinary User soft-delete scope and the common user-before-source/Key order.
func (s *walletLockTiming) lockFinancialUserRecord(tx *gorm.DB, userID int) (*User, error) {
	if tx == nil || userID <= 0 {
		return nil, errors.New("invalid financial user lock")
	}
	if s != nil {
		s.lockQueryStarted = time.Now()
	}
	var user User
	err := lockForUpdate(tx).First(&user, userID).Error
	if s != nil {
		s.lockReturned = time.Now()
		s.lockAcquired = err == nil
	}
	if err != nil {
		return nil, err
	}
	RecordBillingRootLock(tx.Statement.Context, true)
	return &user, nil
}

func (s *walletLockTiming) finish(txErr error) {
	if s == nil {
		return
	}
	// Measurements are emitted only after GORM returns from COMMIT/ROLLBACK.
	// No user ID, request ID, SQL text, amounts or error details enter the log.
	report := s.report(time.Now(), txErr == nil)
	if encoded, err := common.Marshal(report); err == nil {
		common.SysLog("wallet_lock_timing " + string(encoded))
	}
}

func (s *walletLockTiming) report(returned time.Time, commitAcknowledged bool) walletLockTimingReport {
	report := walletLockTimingReport{
		Operation:          s.operation,
		TxReturnUS:         returned.Sub(s.started).Microseconds(),
		CommitAcknowledged: commitAcknowledged,
	}
	if !s.entered.IsZero() {
		// Includes pool checkout/connection setup and BEGIN, not pure pool wait.
		us := s.entered.Sub(s.started).Microseconds()
		report.PoolAndBeginUS = &us
	}
	if !s.entered.IsZero() && !s.lockQueryStarted.IsZero() {
		us := s.lockQueryStarted.Sub(s.entered).Microseconds()
		report.BeforeWalletQueryUS = &us
	}
	if !s.entered.IsZero() && !s.callbackReturned.IsZero() {
		us := s.callbackReturned.Sub(s.entered).Microseconds()
		report.TransactionCallbackUS = &us
		tailUS := returned.Sub(s.callbackReturned).Microseconds()
		report.CallbackToTxReturnUS = &tailUS
	}
	if !s.lockReturned.IsZero() {
		// Wall time of SELECT FOR UPDATE includes server execution, transport
		// and scan in addition to any PostgreSQL lock wait.
		us := s.lockReturned.Sub(s.lockQueryStarted).Microseconds()
		report.WalletLockQueryUS = &us
	}
	if s.lockAcquired {
		// This is a client-side proxy for the remaining lock hold, not the
		// exact server release instant, including after a failed COMMIT ACK.
		us := returned.Sub(s.lockReturned).Microseconds()
		report.AfterLockQueryToTxReturnUS = &us
	}
	return report
}
