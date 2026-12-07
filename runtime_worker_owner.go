package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"time"

	"gorm.io/gorm"
)

const standaloneWorkerLockClass = 832653146

// A core worker owns one dedicated PostgreSQL session until all of its
// producers and finalizers join. This excludes another core worker, not a
// legacy combined process or an already dispatched external request.
type standaloneWorkerOwner struct {
	connection *sql.Conn
	schema     int64
	backend    int
	failures   chan error
}

func acquireStandaloneWorkerOwner(ctx context.Context, db *gorm.DB) (*standaloneWorkerOwner, error) {
	if db == nil || db.Dialector == nil || db.Dialector.Name() != "postgres" {
		return nil, errors.New("core worker ownership requires PostgreSQL")
	}
	pool, err := db.DB()
	if err != nil {
		return nil, errors.New("core worker database unavailable")
	}
	if limit := pool.Stats().MaxOpenConnections; limit > 0 && limit < 2 {
		return nil, errors.New("core worker requires at least two primary database connections")
	}
	connection, err := pool.Conn(ctx)
	if err != nil {
		return nil, errors.New("core worker owner connection unavailable")
	}
	owner := &standaloneWorkerOwner{connection: connection, failures: make(chan error, 1)}
	var held bool
	if err = connection.QueryRowContext(ctx, `SELECT pg_catalog.pg_try_advisory_lock($1, current_schema()::regnamespace::oid::int), current_schema()::regnamespace::oid, pg_catalog.pg_backend_pid()`, standaloneWorkerLockClass).
		Scan(&held, &owner.schema, &owner.backend); err != nil || !held {
		owner.close()
		return nil, errors.New("core worker owner unavailable; another worker may still own this schema")
	}
	if err := owner.check(ctx); err != nil {
		owner.close()
		return nil, err
	}
	return owner, nil
}

func (o *standaloneWorkerOwner) check(ctx context.Context) error {
	var held bool
	err := o.connection.QueryRowContext(ctx, `SELECT pg_catalog.pg_backend_pid() = $1 AND EXISTS (
SELECT 1 FROM pg_catalog.pg_locks WHERE locktype = 'advisory' AND pid = pg_catalog.pg_backend_pid()
AND classid = $2::oid AND objid = $3::oid AND objsubid = 2 AND granted)`, o.backend, standaloneWorkerLockClass, o.schema).Scan(&held)
	if err != nil || !held {
		return errors.New("core worker ownership became uncertain")
	}
	return nil
}

func (o *standaloneWorkerOwner) monitor(app *applicationRuntime) {
	app.workers.Go("core-worker-ownership", func(schedule, _ context.Context) {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-schedule.Done():
				return
			case <-ticker.C:
			}
			ctx, cancel := context.WithTimeout(schedule, 2*time.Second)
			err := o.check(ctx)
			cancel()
			if schedule.Err() != nil {
				return
			}
			if err != nil {
				// Ownership uncertainty stops new work immediately. Ordinary
				// shutdown still joins existing refunds and finalizers.
				app.gate.BeginDrain()
				app.workers.BeginDrain()
				app.workers.ForceCancel()
				if app.pluginRefresh != nil {
					app.pluginRefresh.BeginDrain()
					app.pluginRefresh.ForceCancel()
				}
				o.failures <- err
				return
			}
		}
	})
}

func (o *standaloneWorkerOwner) close() {
	if o == nil || o.connection == nil {
		return
	}
	// A pooled Conn.Close alone would retain its session lock. Discard the
	// physical connection even if an unlock response could not be confirmed.
	_ = o.connection.Raw(func(any) error { return driver.ErrBadConn })
	_ = o.connection.Close()
}
