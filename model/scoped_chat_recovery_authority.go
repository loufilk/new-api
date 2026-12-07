package model

import (
	"database/sql"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

const scopedChatRecoveryAuthorityUnqualified = "settlement_authority_unqualified"

// Existing settlement recovery reads the process-global root and uses the
// standard (unqualified) model names. Matching a database name or even a SQL
// driver pool is not enough: the two roots could use different table naming
// or transaction behavior. This cold scoped check does not change any ordinary
// reservation, settlement, or worker query.
func (s *ScopedChatClaimStore) mainRecoveryPool() *sql.DB {
	main := DB
	if s == nil || main == nil || s.db != main || main.Config == nil || main.Statement == nil ||
		main.Error != nil || main.DryRun || main.PrepareStmt || main.DisableNestedTransaction ||
		main.Dialector == nil || main.Dialector.Name() != "postgres" || !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		return nil
	}
	naming, standard := main.NamingStrategy.(schema.NamingStrategy)
	if !standard || naming.TablePrefix != "" || naming.SingularTable || naming.NameReplacer != nil || naming.NoLowerCase {
		return nil
	}
	pool, native := main.Statement.ConnPool.(*sql.DB)
	if !native || pool == nil || main.ConnPool != pool {
		return nil
	}
	return pool
}

// Capture the configuration actually used to open the imminent transaction.
// A later match to today's global root cannot prove this transaction began on
// its native pool. The scoped observer passes this exact opener to Transaction.
func (s *ScopedChatClaimStore) mainRecoveryOpenerPool(opener *gorm.DB) *sql.DB {
	pool := s.mainRecoveryPool()
	if pool == nil || opener == nil || opener.Config == nil || opener.Statement == nil ||
		opener.Config.ConnPool != pool || opener.Statement.ConnPool != pool {
		return nil
	}
	return pool
}

// Call only inside the existing store-owned transaction, after its writer
// guard succeeds. Make *that session's* normal table resolution match the
// explicit public-table claim/observation. Reject a temp/user schema or a
// role substitution; do not SET a GUC or relax the guard to make it pass.
// This does not inspect other sessions, certify worker rollout, or fence old
// processes; cross-process proof and stable configuration remain prerequisites.
const scopedChatRecoverySessionSQL = `SELECT pg_catalog.current_schemas(true) OPERATOR(pg_catalog.=)
  ARRAY['pg_catalog','public']::pg_catalog.name[]
  AND current_user OPERATOR(pg_catalog.=) session_user`

func (s *ScopedChatClaimStore) qualifyMainRecoveryTx(tx *gorm.DB, pool *sql.DB) (*sql.DB, error) {
	// GORM's Begin replaces only Statement.ConnPool with *sql.Tx. The
	// transaction config still names the native pool captured before Begin.
	if pool == nil || s.mainRecoveryPool() != pool || tx == nil || tx.Config == nil || tx.Config.ConnPool != pool ||
		tx.Statement == nil || tx.Statement.Context == nil ||
		tx.Dialector == nil || tx.Dialector.Name() != "postgres" || tx.DryRun || tx.PrepareStmt || tx.Error != nil {
		return nil, nil
	}
	if underlying, native := tx.Statement.ConnPool.(*sql.Tx); !native || underlying == nil {
		return nil, nil
	}
	var sameSchemaAndRole bool
	query := tx.Session(&gorm.Session{NewDB: true})
	if err := query.Raw(scopedChatRecoverySessionSQL).Row().Scan(&sameSchemaAndRole); err != nil {
		// SQL failure can abort the transaction. Do not claim the evidence was
		// recorded, and never route this error into ordinary settlement/refund.
		return nil, err
	}
	if !sameSchemaAndRole || s.mainRecoveryPool() != pool {
		return nil, nil
	}
	return pool, nil
}

func holdScopedChatUnqualifiedRecovery(row *scopedChatDispatchRow) {
	if row != nil && row.ReviewReason == "" {
		row.ReviewReason = scopedChatRecoveryAuthorityUnqualified
	}
}
