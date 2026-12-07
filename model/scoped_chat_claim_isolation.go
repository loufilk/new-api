package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var ErrScopedChatWriterGuard = errors.New("scoped Chat writer identity is unavailable")

// This is a database-actor guard, NOT proof of no egress, old-process drain,
// application identity, or complete fencing of all existing financial writers.
// There is deliberately no exported constructor or application startup caller.
// Only a separately reviewed, owned isolated-cluster bootstrap may use it.
type scopedChatWriterExpectation struct {
	systemID                        string
	databaseOID, loginOID, ownerOID int64
	generation                      int64
	nonce                           [sha256.Size]byte
}

func (scopedChatWriterExpectation) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "<scoped Chat writer expectation>")
}

func (e scopedChatWriterExpectation) valid() bool {
	systemID, err := strconv.ParseUint(e.systemID, 10, 64)
	return err == nil && systemID != 0 && strconv.FormatUint(systemID, 10) == e.systemID &&
		e.databaseOID > 0 && e.databaseOID <= math.MaxUint32 && e.loginOID > 0 && e.loginOID <= math.MaxUint32 &&
		e.ownerOID > 0 && e.ownerOID <= math.MaxUint32 && e.loginOID != e.ownerOID &&
		e.generation > 0 && e.nonce != [sha256.Size]byte{}
}

// The independent bootstrap installs this exact body as a SECURITY DEFINER
// function owned by a restricted NOLOGIN owner. Runtime receives EXECUTE only,
// never UPDATE on the control row: SELECT FOR SHARE itself requires UPDATE
// permission, so the lock must be acquired by the narrow definer instead.
// The owner requires only EXECUTE on pg_catalog.pg_control_system in addition
// to ownership of the private control objects. No application migration calls
// or installs this body. The generation row is locked until the caller's outer
// transaction ends; advancing it must take FOR UPDATE in a separate transaction.
const scopedChatWriterGuardBody = `
DECLARE
  g newapi_scoped_chat_control_v1.guard%ROWTYPE;
  actual_login pg_catalog.oid;
BEGIN
  SELECT oid INTO STRICT actual_login FROM pg_catalog.pg_roles WHERE rolname = session_user;
  SELECT * INTO STRICT g FROM newapi_scoped_chat_control_v1.guard WHERE singleton FOR SHARE;
  IF p_generation IS NULL OR p_generation <= 0 OR p_nonce IS NULL
     OR p_nonce !~ '^[0-9a-f]{64}$'
     OR g.generation IS DISTINCT FROM p_generation
     OR g.nonce IS DISTINCT FROM p_nonce
     OR g.login_oid IS DISTINCT FROM actual_login THEN
    RAISE EXCEPTION USING ERRCODE='42501', MESSAGE='scoped_chat_writer_denied';
  END IF;
  RETURN QUERY SELECT c.system_identifier::pg_catalog.text, d.oid, actual_login, g.generation
    FROM pg_catalog.pg_control_system() c
    JOIN pg_catalog.pg_database d ON d.datname = pg_catalog.current_database();
END
`

// Pin both the actual session and the exact private implementation before
// invoking it. The outer check does not borrow the session search_path: catalog
// names, types and operators are fully qualified, including names resolved by
// to_regprocedure. The definer additionally places pg_temp after pg_catalog.
// No caller-supplied SQL, role, schema, function name or GUC can substitute for
// session_user. Existing privileges elsewhere are not presented as audited here.
const scopedChatWriterCatalogCheck = `SELECT
  a.oid::pg_catalog.int8 OPERATOR(pg_catalog.=) ?
  AND a.oid OPERATOR(pg_catalog.=) b.oid
  AND o.oid::pg_catalog.int8 OPERATOR(pg_catalog.=) ?
  AND a.oid OPERATOR(pg_catalog.<>) o.oid
  AND a.rolcanlogin AND NOT a.rolsuper AND NOT a.rolcreatedb AND NOT a.rolcreaterole
  AND NOT a.rolreplication AND NOT a.rolbypassrls
  AND NOT o.rolcanlogin AND NOT o.rolsuper AND NOT o.rolcreatedb AND NOT o.rolcreaterole
  AND NOT o.rolreplication AND NOT o.rolbypassrls
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m
                  WHERE m.member OPERATOR(pg_catalog.=) a.oid
                     OR m.member OPERATOR(pg_catalog.=) o.oid
                     OR m.roleid OPERATOR(pg_catalog.=) a.oid
                     OR m.roleid OPERATOR(pg_catalog.=) o.oid)
  AND d.oid::pg_catalog.int8 OPERATOR(pg_catalog.=) ?
  AND d.datdba OPERATOR(pg_catalog.<>) a.oid
  AND d.datdba OPERATOR(pg_catalog.<>) o.oid
  AND n.nspowner OPERATOR(pg_catalog.=) o.oid AND pg_catalog.has_schema_privilege(a.oid, n.oid, 'USAGE')
  AND NOT pg_catalog.has_schema_privilege(a.oid, n.oid, 'CREATE')
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.aclexplode(COALESCE(n.nspacl, pg_catalog.acldefault('n', n.nspowner))) x
                  WHERE (x.grantee OPERATOR(pg_catalog.<>) a.oid AND x.grantee OPERATOR(pg_catalog.<>) o.oid)
                     OR (x.grantee OPERATOR(pg_catalog.=) a.oid AND x.is_grantable))
  AND p.proowner OPERATOR(pg_catalog.=) o.oid AND p.prosecdef
  AND p.prokind OPERATOR(pg_catalog.=) 'f' AND p.proretset
  AND p.provolatile OPERATOR(pg_catalog.=) 'v' AND p.proparallel OPERATOR(pg_catalog.=) 'u'
  AND p.prosupport::pg_catalog.oid OPERATOR(pg_catalog.=) 0::pg_catalog.oid
  AND l.lanname OPERATOR(pg_catalog.=) 'plpgsql'
  AND p.proconfig OPERATOR(pg_catalog.=) ARRAY['search_path=pg_catalog, pg_temp']::pg_catalog.text[]
  AND p.prosrc OPERATOR(pg_catalog.=) ? AND pg_catalog.has_function_privilege(a.oid, p.oid, 'EXECUTE')
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.aclexplode(COALESCE(p.proacl, pg_catalog.acldefault('f', p.proowner))) x
                  WHERE (x.grantee OPERATOR(pg_catalog.<>) a.oid AND x.grantee OPERATOR(pg_catalog.<>) o.oid)
                     OR (x.grantee OPERATOR(pg_catalog.=) a.oid AND x.is_grantable))
  AND c.relowner OPERATOR(pg_catalog.=) o.oid AND c.relkind OPERATOR(pg_catalog.=) 'r'
  AND c.relpersistence OPERATOR(pg_catalog.=) 'p'
  AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity
  AND NOT pg_catalog.has_table_privilege(a.oid, c.oid, 'SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN')
  AND NOT pg_catalog.has_any_column_privilege(a.oid, c.oid, 'SELECT,INSERT,UPDATE,REFERENCES')
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.aclexplode(COALESCE(c.relacl, pg_catalog.acldefault('r', c.relowner))) x
                  WHERE x.grantee OPERATOR(pg_catalog.<>) o.oid)
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute col
                  CROSS JOIN LATERAL pg_catalog.aclexplode(COALESCE(col.attacl, ARRAY[]::pg_catalog.aclitem[])) x
                  WHERE col.attrelid OPERATOR(pg_catalog.=) c.oid
                    AND col.attnum OPERATOR(pg_catalog.>) 0
                    AND x.grantee OPERATOR(pg_catalog.<>) o.oid)
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_trigger t WHERE t.tgrelid OPERATOR(pg_catalog.=) c.oid AND NOT t.tgisinternal)
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_rewrite r WHERE r.ev_class OPERATOR(pg_catalog.=) c.oid)
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i
                  WHERE i.inhrelid OPERATOR(pg_catalog.=) c.oid OR i.inhparent OPERATOR(pg_catalog.=) c.oid)
  AND pg_catalog.current_setting('server_version_num') OPERATOR(pg_catalog.=) '180006'
  AND pg_catalog.current_setting('fsync') OPERATOR(pg_catalog.=) 'on'
  AND pg_catalog.current_setting('full_page_writes') OPERATOR(pg_catalog.=) 'on'
  AND (pg_catalog.current_setting('synchronous_commit') OPERATOR(pg_catalog.=) 'on'
       OR pg_catalog.current_setting('synchronous_commit') OPERATOR(pg_catalog.=) 'remote_apply')
FROM pg_catalog.pg_roles a
JOIN pg_catalog.pg_roles b ON b.rolname OPERATOR(pg_catalog.=) current_user
JOIN pg_catalog.pg_roles o ON o.oid::pg_catalog.int8 OPERATOR(pg_catalog.=) ?
JOIN pg_catalog.pg_database d ON d.datname OPERATOR(pg_catalog.=) pg_catalog.current_database()
JOIN pg_catalog.pg_namespace n ON n.nspname OPERATOR(pg_catalog.=) 'newapi_scoped_chat_control_v1'
JOIN pg_catalog.pg_proc p ON p.oid OPERATOR(pg_catalog.=) pg_catalog.to_regprocedure('newapi_scoped_chat_control_v1.require_writer(pg_catalog.int8,pg_catalog.text)')::pg_catalog.oid
  AND p.pronamespace OPERATOR(pg_catalog.=) n.oid
JOIN pg_catalog.pg_language l ON l.oid OPERATOR(pg_catalog.=) p.prolang
JOIN pg_catalog.pg_class c ON c.oid OPERATOR(pg_catalog.=) pg_catalog.to_regclass('newapi_scoped_chat_control_v1.guard')::pg_catalog.oid
  AND c.relnamespace OPERATOR(pg_catalog.=) n.oid
WHERE a.rolname OPERATOR(pg_catalog.=) session_user`

// The caller owns lifecycle cancellation and actual deployment provenance.
// A successful constructor does NOT issue a dispatch capability. Each ledger
// transaction must independently acquire the database guard as its first step.
// The private factory cannot be invoked from main/service/relay packages.
func newScopedChatClaimStoreForIsolatedWriter(lifetime context.Context, db *gorm.DB, expected scopedChatWriterExpectation) (ScopedChatClaimStore, error) {
	if lifetime == nil || lifetime.Err() != nil || !expected.valid() || db == nil || db.Config == nil ||
		db.Statement == nil || db.Dialector == nil || db.Dialector.Name() != "postgres" || db.Error != nil ||
		db.DryRun || db.PrepareStmt || db.DisableNestedTransaction || db.Statement.ConnPool == nil {
		return ScopedChatClaimStore{}, ErrScopedChatWriterGuard
	}
	if _, nested := db.Statement.ConnPool.(gorm.TxCommitter); nested {
		return ScopedChatClaimStore{}, ErrScopedChatWriterGuard
	}
	// A bounded initial observation catches wrong instance/identity before
	// returning a store. It is never a cached authorization for future calls.
	ctx, cancel := context.WithTimeout(lifetime, 2*time.Second)
	defer cancel()
	check := func(tx *gorm.DB) error { return checkScopedChatWriterTx(lifetime, tx, expected) }
	if err := db.Session(&gorm.Session{NewDB: true, Context: ctx, Logger: logger.Discard}).Transaction(check); err != nil ||
		ctx.Err() != nil || lifetime.Err() != nil {
		return ScopedChatClaimStore{}, ErrScopedChatWriterGuard
	}
	// This is only the local issuer's lifetime, not a database epoch change or
	// evidence that a previously emitted network request has been withdrawn.
	// The store burns a committed one-shot claim before checking this closure.
	return ScopedChatClaimStore{db: db, checkTx: check, writerAlive: func() bool { return lifetime.Err() == nil }}, nil
}

func checkScopedChatWriterTx(lifetime context.Context, tx *gorm.DB, expected scopedChatWriterExpectation) error {
	if lifetime == nil || lifetime.Err() != nil || !expected.valid() || tx == nil || tx.Config == nil ||
		tx.Statement == nil || tx.Statement.Context == nil || tx.Statement.Context.Err() != nil ||
		tx.Dialector == nil || tx.Dialector.Name() != "postgres" || tx.Error != nil || tx.DryRun || tx.PrepareStmt {
		return ErrScopedChatWriterGuard
	}
	// No savepoint, borrowed wrapper, dry-run pool or synthetic query adapter
	// is accepted as the underlying transaction of this isolated guard.
	if _, ok := tx.Statement.ConnPool.(*sql.Tx); !ok {
		return ErrScopedChatWriterGuard
	}
	ctx, cancel := context.WithTimeout(tx.Statement.Context, 2*time.Second)
	defer cancel()
	stopLifetime := context.AfterFunc(lifetime, cancel)
	defer stopLifetime()
	query := tx.Session(&gorm.Session{NewDB: true, Context: ctx, Logger: logger.Discard})
	var valid bool
	if err := query.Raw(scopedChatWriterCatalogCheck, expected.loginOID, expected.ownerOID, expected.databaseOID,
		scopedChatWriterGuardBody, expected.ownerOID).Row().Scan(&valid); err != nil || !valid {
		return ErrScopedChatWriterGuard
	}
	var systemID string
	var databaseOID, loginOID, generation int64
	err := query.Raw(`SELECT system_identifier, database_oid::pg_catalog.int8, login_oid::pg_catalog.int8, generation
FROM newapi_scoped_chat_control_v1.require_writer(CAST(? AS pg_catalog.int8), CAST(? AS pg_catalog.text))`, expected.generation, hex.EncodeToString(expected.nonce[:])).
		Row().Scan(&systemID, &databaseOID, &loginOID, &generation)
	if err != nil || ctx.Err() != nil || lifetime.Err() != nil || systemID != expected.systemID ||
		databaseOID != expected.databaseOID || loginOID != expected.loginOID || generation != expected.generation {
		return ErrScopedChatWriterGuard
	}
	return nil
}
