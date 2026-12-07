//go:build billing_lane_original_key_fence_qa && !scoped_chat_original_pg_qa

package model

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// SOURCE ONLY / UNRUN. This file is test-only, additionally build-tagged, and
// has no application constructor. It is not a production revocation adapter.
// A separate trusted installer must prepare the fixed disposable fixture. No
// DSN, role, action, identity, callback or SQL string is accepted from callers.
const (
	laneKeyFenceQADatabase = "newapi_lane_fixture_key_fence"
	laneKeyFenceQARuntime  = "newapi_lane_fixture_key_writer"
	laneKeyFenceQAOwner    = "newapi_lane_fixture_schema_owner"
	laneKeyFenceQAOld      = "newapi_lane_fixture_old_writer"
	laneKeyFenceQAPort     = 55486
	laneKeyFenceQAUserID   = 910001
	laneKeyFenceQATokenID  = 910002
)

var errLaneKeyFenceQA = errors.New("isolated original Key writer fence refused")

// The handle is minted only by the fixed native opener. It never accepts GORM
// callbacks, an arbitrary pool, a supplied identity proof, or a captured read
// buffer. Both effective old-role privileges and the live transaction actor
// are checked at every preparation, before original status or grant writes.
type laneKeyFenceQAWriter struct {
	pool       *sql.DB
	db         *gorm.DB
	identityMu sync.Mutex
	identity   laneKeyFenceQANativeIdentity
}

// Pinned from the first successfully checked native transaction of this
// fixed opener, never from input claims. Every subsequent transaction compares
// these actual identifiers, so a replaced database/role/schema fails closed.
type laneKeyFenceQANativeIdentity struct {
	systemID                                  string
	database, runtime, owner, retired, schema int64
}

func (id laneKeyFenceQANativeIdentity) valid() bool {
	system, err := strconv.ParseUint(id.systemID, 10, 64)
	return err == nil && system > 0 && strconv.FormatUint(system, 10) == id.systemID &&
		id.database > 0 && id.runtime > 0 && id.owner > 0 && id.retired > 0 && id.schema > 0 &&
		id.runtime != id.owner && id.runtime != id.retired && id.owner != id.retired
}

func laneKeyFenceQABinding() billingLaneV1Binding {
	return billingLaneV1Binding{LaneID: "original-key-fence-qa", Epoch: 1, Generation: 1,
		UserID: laneKeyFenceQAUserID, TokenID: laneKeyFenceQATokenID,
		TokenFingerprint: BillingTokenFingerprint("fixture-only-not-a-usable-key-original-fence"),
		TokenRevision:    1, UserAuthVersion: 1, UserRevision: 1}
}

func openLaneKeyFenceQAWriter(ctx context.Context) (*laneKeyFenceQAWriter, error) {
	if ctx == nil || ctx.Err() != nil || common.RedisEnabled ||
		!common.UsingMainDatabase(common.DatabaseTypePostgreSQL) || billingLaneV1CredentialIntegration {
		return nil, errLaneKeyFenceQA
	}
	// Literal local address, fixed synthetic credential, no environment target.
	// The strict test bootstrap rejects all inherited PG* variables first.
	cfg, err := pgx.ParseConfig("host=127.0.0.1 port=55486 dbname=newapi_lane_fixture_key_fence user=newapi_lane_fixture_key_writer password=disposable-fixture-only sslmode=disable connect_timeout=2")
	if err != nil || cfg.Host != "127.0.0.1" || cfg.Port != laneKeyFenceQAPort ||
		cfg.Database != laneKeyFenceQADatabase || cfg.User != laneKeyFenceQARuntime ||
		cfg.Password != "disposable-fixture-only" || cfg.TLSConfig != nil || len(cfg.Fallbacks) != 0 {
		return nil, errLaneKeyFenceQA
	}
	cfg.RuntimeParams = map[string]string{"application_name": "newapi_lane_key_fence_qa", "search_path": "public",
		"statement_timeout": "3000", "lock_timeout": "1000", "idle_in_transaction_session_timeout": "5000"}
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	pool := stdlib.OpenDB(*cfg)
	pool.SetMaxOpenConns(2)
	pool.SetMaxIdleConns(2)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}),
		&gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		_ = pool.Close()
		return nil, errLaneKeyFenceQA
	}
	return &laneKeyFenceQAWriter{pool: pool, db: db}, nil
}

func (w *laneKeyFenceQAWriter) begin(ctx context.Context) (*gorm.DB, error) {
	if w == nil || w.pool == nil || w.db == nil || ctx == nil || ctx.Err() != nil ||
		common.RedisEnabled || !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) || billingLaneV1CredentialIntegration {
		return nil, errLaneKeyFenceQA
	}
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > 15*time.Second {
		return nil, errLaneKeyFenceQA
	}
	if w.db.Statement == nil || w.db.Statement.ConnPool != w.pool || w.db.Config.ConnPool != w.pool {
		return nil, errLaneKeyFenceQA
	}
	tx := w.db.WithContext(ctx).Begin(&sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if tx.Error != nil {
		return nil, errLaneKeyFenceQA
	}
	if err := w.requireFencedTx(tx); err != nil {
		_ = tx.Rollback().Error
		return nil, err
	}
	return tx, nil
}

// This is a fence for the three fixed isolated roles, not a claim about every
// production writer. The trusted fixture administrator must remain quiescent:
// PostgreSQL superusers can always alter roles/ACLs outside application control.
// No retained role-owned prepared transaction, live old session, inherited role,
// column grant or SECURITY DEFINER escape may survive the old-role fence.
const laneKeyFenceQACatalog = `SELECT
 pg_catalog.current_database()=? AND current_user=? AND session_user=?
 AND pg_catalog.inet_server_addr()='127.0.0.1'::inet AND pg_catalog.inet_server_port()=?
 AND pg_catalog.current_setting('server_version_num')='180006'
 AND pg_catalog.current_setting('fsync')='on' AND pg_catalog.current_setting('full_page_writes')='on'
 AND pg_catalog.current_setting('synchronous_commit')='on' AND pg_catalog.current_setting('max_prepared_transactions')='0'
 AND pg_catalog.current_setting('transaction_isolation')='read committed' AND NOT pg_catalog.pg_is_in_recovery()
 AND pg_catalog.current_schemas(true)=ARRAY['pg_catalog','public']::name[]
 AND r.rolcanlogin AND NOT o.rolcanlogin AND NOT old.rolcanlogin
 AND NOT (r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
 AND NOT (o.rolsuper OR o.rolcreatedb OR o.rolcreaterole OR o.rolreplication OR o.rolbypassrls)
 AND NOT (old.rolsuper OR old.rolcreatedb OR old.rolcreaterole OR old.rolreplication OR old.rolbypassrls)
 AND d.datdba=o.oid AND n.nspowner=o.oid
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m WHERE m.member IN (r.oid,o.oid,old.oid) OR m.roleid IN (r.oid,o.oid,old.oid))
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_stat_activity a WHERE a.datid=d.oid AND a.usesysid IN (old.oid,o.oid))
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_prepared_xacts WHERE database=pg_catalog.current_database())
 AND NOT pg_catalog.has_database_privilege(r.oid,d.oid,'CREATE,TEMP')
 AND NOT pg_catalog.has_database_privilege(old.oid,d.oid,'CONNECT,CREATE,TEMP')
 AND pg_catalog.has_schema_privilege(r.oid,n.oid,'USAGE') AND NOT pg_catalog.has_schema_privilege(r.oid,n.oid,'CREATE')
 AND NOT pg_catalog.has_schema_privilege(old.oid,n.oid,'CREATE')
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_namespace ns WHERE ns.nspname !~ '^pg_' AND ns.nspname<>'information_schema' AND ns.nspname<>'public')
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_class c WHERE c.relnamespace=n.oid
   AND c.relkind IN ('r','p','v','m','f') AND c.relname NOT IN ('users','tokens','billing_lane_grants_v1','billing_finalizations'))
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace pn ON pn.oid=p.pronamespace
   WHERE p.prosecdef AND pn.nspname !~ '^pg_' AND
    (pg_catalog.has_function_privilege(old.oid,p.oid,'EXECUTE') OR pg_catalog.has_function_privilege(r.oid,p.oid,'EXECUTE')))
 AND (SELECT pg_catalog.count(*)=4 AND pg_catalog.bool_and(c.relkind='r' AND c.relpersistence='p' AND c.relowner=o.oid
   AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity AND NOT pg_catalog.row_security_active(c.oid)
   AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE i.inhrelid=c.oid OR i.inhparent=c.oid)
   AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_rewrite rw WHERE rw.ev_class=c.oid)
   AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_trigger t WHERE t.tgrelid=c.oid AND NOT t.tgisinternal)
   AND pg_catalog.has_table_privilege(r.oid,c.oid,'SELECT')
   AND NOT pg_catalog.has_table_privilege(r.oid,c.oid,'INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN')
   AND NOT pg_catalog.has_table_privilege(old.oid,c.oid,'INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN')
   AND NOT pg_catalog.has_any_column_privilege(old.oid,c.oid,'INSERT,UPDATE,REFERENCES'))
  FROM pg_catalog.pg_class c WHERE c.relnamespace=n.oid AND c.relname IN ('users','tokens','billing_lane_grants_v1','billing_finalizations'))
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a JOIN pg_catalog.pg_class c ON c.oid=a.attrelid
   WHERE c.relnamespace=n.oid AND c.relname IN ('users','tokens','billing_lane_grants_v1','billing_finalizations') AND a.attnum>0 AND NOT a.attisdropped
   AND (pg_catalog.has_column_privilege(r.oid,c.oid,a.attnum,'INSERT,REFERENCES') OR
     pg_catalog.has_column_privilege(r.oid,c.oid,a.attnum,'UPDATE') IS DISTINCT FROM
       ((c.relname='users' AND a.attname='auth_version') OR
        (c.relname='tokens' AND a.attname IN ('status','cache_revision')) OR
        (c.relname='billing_lane_grants_v1' AND a.attname='phase'))))
 , sys.system_identifier::text, d.oid::bigint,r.oid::bigint,o.oid::bigint,old.oid::bigint,n.oid::bigint
 FROM pg_catalog.pg_control_system() sys CROSS JOIN pg_catalog.pg_database d JOIN pg_catalog.pg_namespace n ON n.nspname='public'
 JOIN pg_catalog.pg_roles r ON r.rolname=? JOIN pg_catalog.pg_roles o ON o.rolname=? JOIN pg_catalog.pg_roles old ON old.rolname=?
 WHERE d.datname=pg_catalog.current_database()`

func (w *laneKeyFenceQAWriter) requireFencedTx(tx *gorm.DB) error {
	if w == nil || w.pool == nil || tx == nil || tx.Config == nil || tx.Statement == nil ||
		tx.Dialector == nil || tx.Dialector.Name() != "postgres" || tx.DryRun || tx.Error != nil ||
		tx.PrepareStmt || common.RedisEnabled || billingLaneV1CredentialIntegration ||
		!common.UsingMainDatabase(common.DatabaseTypePostgreSQL) || tx.Statement.Context == nil || tx.Statement.Context.Err() != nil {
		return errLaneKeyFenceQA
	}
	if _, ok := tx.Statement.ConnPool.(*sql.Tx); !ok || tx.Config.ConnPool != w.pool {
		return errLaneKeyFenceQA
	}
	var ok bool
	var identity laneKeyFenceQANativeIdentity
	err := tx.Session(&gorm.Session{NewDB: true}).Raw(laneKeyFenceQACatalog,
		laneKeyFenceQADatabase, laneKeyFenceQARuntime, laneKeyFenceQARuntime, laneKeyFenceQAPort,
		laneKeyFenceQARuntime, laneKeyFenceQAOwner, laneKeyFenceQAOld).Row().Scan(&ok, &identity.systemID, &identity.database, &identity.runtime, &identity.owner, &identity.retired, &identity.schema)
	if err != nil || !ok || !identity.valid() {
		return errLaneKeyFenceQA // never echo a PG error or credential
	}
	var fixtureOnly bool
	if err := tx.Raw(`SELECT (SELECT count(*) FROM public.users)=1 AND
 (SELECT count(*) FROM public.tokens)=1 AND
 EXISTS (SELECT 1 FROM public.users WHERE id=? AND username='original-fence-qa') AND
 EXISTS (SELECT 1 FROM public.tokens WHERE id=? AND user_id=? AND name='original-fence-qa' AND "key"=?) AND
 (SELECT count(*) FROM public.billing_finalizations) BETWEEN 1 AND 4 AND
 NOT EXISTS (SELECT 1 FROM public.billing_finalizations WHERE source <> 'lane_paid_v1'
   OR user_id <> 910001 OR token_id <> 910002 OR request_id NOT LIKE 'original-key-fence-qa-%')`,
		laneKeyFenceQAUserID, laneKeyFenceQATokenID, laneKeyFenceQAUserID, "fixture-only-not-a-usable-key-original-fence").Row().Scan(&fixtureOnly); err != nil || !fixtureOnly {
		return errLaneKeyFenceQA
	}
	w.identityMu.Lock()
	defer w.identityMu.Unlock()
	if !w.identity.valid() {
		w.identity = identity
	} else if w.identity != identity {
		return errLaneKeyFenceQA
	}
	return nil
}

// prepareDisableTx leaves COMMIT to this exact native caller. User -> Key ->
// grant is the only row-lock order: the unchanged original status writer runs
// first, and its uncommitted revision/status changes roll back on ANY later
// rejection. Dispatch can finish before the grant stop, but never after a
// committed stop. No root lock is acquired after the grant.
func (w *laneKeyFenceQAWriter) prepareDisableTx(tx *gorm.DB) error {
	if err := w.requireFencedTx(tx); err != nil {
		return err
	}
	b := laneKeyFenceQABinding()
	selected := Token{Id: b.TokenID, UserId: b.UserID}
	original, previous, err := selected.updateStatusForOwnerTx(tx, b.UserAuthVersion, nil, nil, common.TokenStatusDisabled)
	if err != nil {
		return errLaneKeyFenceQA
	}
	// The returned snapshot retains the original revision. It is not authority
	// by itself: the same live TX above locked and changed this exact Key.
	if previous != common.TokenStatusEnabled || original.CacheRevision != b.TokenRevision ||
		original.UserId != b.UserID || original.Id != b.TokenID || original.UnlimitedQuota ||
		original.RemainQuota < 0 || original.ExpiredTime != -1 || original.DeletedAt.Valid ||
		original.SmartRouting || original.CrossGroupRetry || strings.TrimSpace(original.AutoGroups) != "" ||
		original.Name != "original-fence-qa" || original.Group != "fixture-group" || BillingTokenFingerprint(original.Key) != b.TokenFingerprint {
		return errLaneKeyFenceQA
	}
	var user User
	if err := tx.Session(&gorm.Session{NewDB: true}).First(&user, b.UserID).Error; err != nil ||
		user.Username != "original-fence-qa" || user.CacheRevision != b.UserRevision || user.QuotaPaid < 0 || user.Quota != user.QuotaPaid ||
		user.QuotaBonus != 0 || user.QuotaReward != 0 || user.DeletedAt.Valid {
		return errLaneKeyFenceQA
	}
	var grants []billingLaneV1Grant
	// No current-generation filter before enumeration: a second/different
	// active epoch, holder, or original owner must be observed and refused.
	err = tx.Session(&gorm.Session{NewDB: true}).Table("public.billing_lane_grants_v1").
		Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).Where("token_id = ? AND phase <> 'drained'", b.TokenID).
		Order("lane_id, funding_epoch").Limit(2).Find(&grants).Error
	if err != nil || requireLaneKeyFenceQAExactGrant(grants) != nil {
		return errLaneKeyFenceQA
	}
	// This narrowly permissioned four-table legacy fixture deliberately has
	// no dispatch-control table. Its catalogue and exact grant are already
	// locked/verified above; retain its phase-only CAS without calling the new
	// funded-lane control-fence primitive or weakening that runtime contract.
	stopped := tx.Session(&gorm.Session{NewDB: true}).Table("public.billing_lane_grants_v1").
		Where("lane_id=? AND funding_epoch=? AND holder_generation=? AND phase='open'", b.LaneID, b.Epoch, b.Generation).
		Update("phase", "stopped")
	if stopped.Error != nil || stopped.RowsAffected != 1 {
		return errLaneKeyFenceQA
	}
	return nil
}

// This pure validation does not confer write/dispatch authority. It is called
// only after actual User/Key and candidate grant locks in prepareDisableTx.
func requireLaneKeyFenceQAExactGrant(grants []billingLaneV1Grant) error {
	if len(grants) != 1 || !grants[0].valid() || !grants[0].Binding.same(laneKeyFenceQABinding()) || grants[0].Phase != "open" {
		return errLaneKeyFenceQA
	}
	return nil
}

func (w *laneKeyFenceQAWriter) disable(ctx context.Context) error {
	tx, err := w.begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback().Error }()
	if err := w.prepareDisableTx(tx); err != nil {
		return err
	}
	if err := tx.Commit().Error; err != nil {
		return errLaneKeyFenceQA
	}
	// COMMIT acknowledgement or context ambiguity is never a retry permit.
	if ctx.Err() != nil {
		return errLaneKeyFenceQA
	}
	return nil
}
