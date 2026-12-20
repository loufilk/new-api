package model

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

//go:embed speed_inbox.sql
var speedInboxDDL string

func MigrateSpeedBillingInbox(db *gorm.DB) error {
	if db == nil || db.Dialector.Name() != "postgres" {
		return ErrSpeedBillingUnavailable
	}
	return db.Transaction(func(tx *gorm.DB) error {
		return tx.Exec(speedInboxDDL).Error
	})
}

// The PostgreSQL inbox is opt-in. Redis consumers remain available for the
// preceding version's stream and its original pending deliveries.
type speedInbox struct {
	db          *gorm.DB
	dir         string
	worker      bool
	acceptBatch *speedInboxAcceptBatcher
}

func openSpeedInbox(ctx context.Context, cfg common.SpeedBillingConfig, consume bool) (*speedInbox, error) {
	dir := os.Getenv("SPEED_BILLING_INBOX_DIR")
	worker := os.Getenv("SPEED_BILLING_INBOX_WORKER") == "1"
	if dir == "" && !worker {
		return nil, nil
	}
	if !filepath.IsAbs(dir) || !cfg.Enabled || cfg.HotSwitchEnabled || !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) || worker && !consume {
		return nil, errors.New("durable billing requires fixed speed mode, PostgreSQL, a mounted directory and a consuming worker")
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return nil, errors.New("billing spool must be a private directory")
	}
	probe, err := os.CreateTemp(dir, ".probe-")
	if err != nil {
		return nil, err
	}
	_ = probe.Close()
	if err = os.Remove(probe.Name()); err != nil {
		return nil, err
	}
	db, kind, err := chooseDB("SQL_DSN", false)
	if err != nil || kind != common.DatabaseTypePostgreSQL {
		return nil, errors.New("cannot open dedicated billing pool")
	}
	// Never log interpolated outbox payloads on a slow query.
	q := &speedInbox{db: db.Session(&gorm.Session{Logger: logger.Discard}), dir: dir, worker: worker}
	q.acceptBatch = newSpeedInboxAcceptBatcher(q)
	pool, err := q.db.DB()
	if err != nil {
		q.close()
		return nil, err
	}
	const maxConnections = 6
	pool.SetMaxOpenConns(maxConnections)
	pool.SetMaxIdleConns(maxConnections)
	pool.SetConnMaxLifetime(5 * time.Minute)
	check, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var ok bool
	err = q.db.WithContext(check).Raw("SELECT has_table_privilege(current_user, 'speed_billing_inbox', 'SELECT') AND has_table_privilege(current_user, 'speed_billing_inbox', 'INSERT') AND (NOT ? OR (has_table_privilege(current_user, 'speed_billing_inbox', 'UPDATE') AND has_table_privilege(current_user, 'speed_billing_inbox', 'DELETE')))", worker).Scan(&ok).Error
	if err != nil || !ok {
		q.close()
		return nil, errors.New("billing inbox is missing or inaccessible")
	}
	return q, nil
}

func (q *speedInbox) close() {
	if q != nil {
		if q.acceptBatch != nil {
			q.acceptBatch.close()
		}
		_ = closeDB(q.db)
	}
}

var errSpeedInboxConflict = errors.New("billing event identity or payload conflict")

func (q *speedInbox) insert(ctx context.Context, e SpeedBillingEvent, payload []byte) error {
	digest := fmt.Sprintf("%x", sha256.Sum256(payload))
	db := q.db.WithContext(ctx)
	result := db.Exec("INSERT INTO speed_billing_inbox(event_id,user_id,digest,payload) VALUES (?,?,?,?) ON CONFLICT (event_id) DO NOTHING", e.EventID, e.UserID, digest, string(payload))
	if result.Error != nil || result.RowsAffected == 1 {
		return result.Error
	}
	return q.checkExisting(ctx, e, digest)
}

func (q *speedInbox) checkExisting(ctx context.Context, e SpeedBillingEvent, digest string) error {
	db := q.db.WithContext(ctx)
	var same bool
	if err := db.Raw("SELECT digest=? AND user_id=? AND state<>'review' FROM speed_billing_inbox WHERE event_id=?", digest, e.UserID, e.EventID).Scan(&same).Error; err != nil {
		return err
	}
	if !same {
		return errSpeedInboxConflict
	}
	return nil
}

func (q *speedInbox) accept(e SpeedBillingEvent) error {
	payload, err := common.Marshal(e)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(750 * time.Millisecond)
	if common.GetSpeedBillingPerformanceConfig().InboxGroupCommitMs > 0 && q.acceptBatch != nil {
		err = q.acceptBatch.submit(e, payload, fmt.Sprintf("%x", sha256.Sum256(payload)), deadline)
	} else {
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		err = q.insert(ctx, e, payload)
		cancel()
	}
	if err == nil || errors.Is(err, errSpeedInboxConflict) {
		return err
	}
	// The insert may already have committed. Retain the original ID and bytes.
	speedBillingCounters.fallback.Add(1)
	if err = q.spool(payload); err != nil {
		return fmt.Errorf("cannot persist billing event: %w", err)
	}
	common.SysError("billing inbox temporarily unavailable; event synced to local spool")
	return nil
}

// Sync contents and directory entry before acknowledging local custody.
// Readers only consume completed .event links. The digest also detects damage.
func (q *speedInbox) spool(payload []byte) error {
	tmp, err := os.CreateTemp(q.dir, ".writing-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(payload)
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	target := filepath.Join(q.dir, fmt.Sprintf("%x.event", sha256.Sum256(payload)))
	if err = os.Link(tmp.Name(), target); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	dir, err := os.Open(q.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func (q *speedInbox) importFiles(ctx context.Context) error {
	dir, err := os.Open(q.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		entries, readErr := dir.ReadDir(128)
		for _, entry := range entries {
			if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".event") {
				continue
			}
			path := filepath.Join(q.dir, entry.Name())
			payload, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			var e SpeedBillingEvent
			if entry.Name() != fmt.Sprintf("%x.event", sha256.Sum256(payload)) || common.Unmarshal(payload, &e) != nil || e.normalize() != nil {
				err = errSpeedInboxConflict
			} else {
				err = q.insert(ctx, e, payload)
			}
			if errors.Is(err, errSpeedInboxConflict) {
				common.SysError("billing spool data or identity mismatch; retained for manual review")
				if err = os.Rename(path, path+".review"); err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return err
			}
			if err = os.Remove(path); err != nil {
				return err
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func (q *speedInbox) recoverFiles(ctx context.Context) {
	nextPrune := time.Now()
	for ctx.Err() == nil {
		cycle, cancel := context.WithTimeout(ctx, 5*time.Second)
		if err := q.importFiles(cycle); err != nil && ctx.Err() == nil {
			common.SysError("billing spool import deferred; files retained")
		}
		if time.Now().After(nextPrune) {
			// Keep permanent receipts. Only completed work is eligible for pruning.
			result := q.db.WithContext(cycle).Exec("DELETE FROM speed_billing_inbox WHERE event_id IN (SELECT event_id FROM speed_billing_inbox WHERE state='done' AND due<now()-interval '24 hours' ORDER BY due LIMIT 2000)")
			if result.Error != nil && ctx.Err() == nil {
				common.SysError("billing inbox cleanup deferred")
			}
			nextPrune = time.Now().Add(30 * time.Second)
		}
		cancel()
		if !speedBillingWait(ctx, time.Second) {
			return
		}
	}
}

type speedInboxRow struct {
	Seq      int64
	EventID  string
	UserID   int
	Payload  string
	Digest   string
	Attempts int
	Lease    string
}

// The first eligible event owns this user's batch. Other consumers must skip
// the entire account, not skip the first row and claim the next one. All
// locks here are on queue rows only and released before the wallet transaction.
func (q *speedInbox) claim(ctx context.Context) ([]speedInboxRow, error) {
	var batch []speedInboxRow
	err := q.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var head struct {
			UserID   int
			Attempts int
		}
		headQuery := `SELECT e.user_id,e.attempts FROM speed_billing_inbox e
WHERE e.state IN ('pending','processing') AND e.due<=now()
 AND NOT EXISTS (SELECT 1 FROM speed_billing_inbox a WHERE a.user_id=e.user_id
 AND a.state IN ('pending','processing') AND
 ((a.state='processing' AND a.due>now()) OR (a.due<=now() AND a.seq<e.seq)))
ORDER BY e.due,e.seq LIMIT 1 FOR UPDATE OF e SKIP LOCKED`
		var headArgs []any
		if linger := common.GetSpeedBillingPerformanceConfig().SettleLingerMs; linger > 0 {
			headQuery = `SELECT e.user_id,e.attempts FROM speed_billing_inbox e
WHERE e.state IN ('pending','processing') AND e.due<=now()-(? * interval '1 millisecond')
 AND NOT EXISTS (SELECT 1 FROM speed_billing_inbox a WHERE a.user_id=e.user_id
 AND a.state IN ('pending','processing') AND
 ((a.state='processing' AND a.due>now()) OR (a.due<=now() AND a.seq<e.seq)))
ORDER BY e.due,e.seq LIMIT 1 FOR UPDATE OF e SKIP LOCKED`
			headArgs = append(headArgs, linger)
		}
		r := tx.Raw(headQuery, headArgs...).Scan(&head)
		if r.Error != nil || r.RowsAffected == 0 {
			return r.Error
		}
		limit := 128
		if head.Attempts > 0 {
			limit = 1
		}
		// A transaction that inserted a lower sequence may have committed
		// after the head scan. Serialize the claim and recheck the live lease.
		var owned bool
		if err := tx.Raw("SELECT pg_try_advisory_xact_lock(723106,hashint8(?::bigint))", head.UserID).Scan(&owned).Error; err != nil || !owned {
			return err
		}
		return tx.Raw(`UPDATE speed_billing_inbox SET state='processing',lease=?,due=now()+interval '45 seconds'
WHERE event_id IN (SELECT event_id FROM speed_billing_inbox
 WHERE user_id=? AND state IN ('pending','processing') AND due<=now()
 ORDER BY seq LIMIT ? FOR UPDATE SKIP LOCKED)
AND NOT EXISTS (SELECT 1 FROM speed_billing_inbox WHERE user_id=? AND state='processing' AND due>now())
RETURNING event_id,user_id,payload,digest,attempts,lease,seq`, common.GetUUID(), head.UserID, limit, head.UserID).Scan(&batch).Error
	})
	return batch, err
}

func (q *speedInbox) finish(ctx context.Context, batch []speedInboxRow, success bool) error {
	ids := make([]string, 0, len(batch))
	for _, row := range batch {
		ids = append(ids, row.EventID)
	}
	db := q.db.WithContext(ctx)
	var res *gorm.DB
	if success {
		res = db.Exec(`UPDATE speed_billing_inbox SET state='done',payload='',due=now(),lease=''
WHERE lease=? AND state='processing' AND event_id IN ?`, batch[0].Lease, ids)
	} else {
		res = db.Exec(`UPDATE speed_billing_inbox SET
 state=CASE WHEN attempts>=5 THEN 'review' ELSE 'pending' END,
 due=now()+CASE attempts WHEN 0 THEN interval '1 second' WHEN 1 THEN interval '5 seconds'
 WHEN 2 THEN interval '30 seconds' WHEN 3 THEN interval '2 minutes' ELSE interval '10 minutes' END,
 attempts=attempts+1,lease='' WHERE lease=? AND state='processing' AND event_id IN ?`, batch[0].Lease, ids)
	}
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != int64(len(ids)) {
		return errors.New("billing inbox lease changed")
	}
	return nil
}

func (q *speedInbox) deliver(batch []speedInboxRow) error {
	// UPDATE RETURNING does not guarantee row order. Reestablish intake order
	// before the existing spend-before-adjustment sort and receipt checks.
	sort.Slice(batch, func(i, j int) bool { return batch[i].Seq < batch[j].Seq })
	events := make([]SpeedBillingEvent, len(batch))
	for i, row := range batch {
		e := &events[i]
		if fmt.Sprintf("%x", sha256.Sum256([]byte(row.Payload))) != row.Digest ||
			common.UnmarshalJsonStr(row.Payload, e) != nil || e.EventID != row.EventID || e.UserID != row.UserID || e.normalize() != nil {
			return errSpeedInboxConflict
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), common.SpeedBillingConfigSnapshot().DBTimeout)
	defer cancel()
	_, err := settleSpeedBillingBatchOn(ctx, q.db, events)
	return err
}

func (q *speedInbox) process(ctx context.Context) {
	for ctx.Err() == nil {
		claimCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		batch, err := q.claim(claimCtx)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				common.SysError("billing inbox claim deferred")
			}
			speedBillingWait(ctx, time.Second)
			continue
		}
		if len(batch) == 0 {
			speedBillingWait(ctx, 100*time.Millisecond)
			continue
		}
		err = q.deliver(batch)
		if err != nil {
			speedBillingCounters.failures.Add(1)
			for _, row := range batch {
				if row.Attempts >= 5 {
					common.SysError(fmt.Sprintf("billing inbox requires review user_id=%d event_digest=%s", row.UserID, row.Digest))
				}
			}
		}
		// A crash here replays the same event after lease expiry. The wallet
		// commit and its unique receipt have already succeeded or rolled back together.
		finishCtx, stop := context.WithTimeout(context.Background(), 2*time.Second)
		if q.finish(finishCtx, batch, err == nil) != nil {
			common.SysError("billing inbox acknowledgement deferred to lease recovery")
		}
		stop()
	}
}
