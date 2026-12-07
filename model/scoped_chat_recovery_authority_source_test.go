package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// Source-only fixtures. No SQL pool is opened; the pointers test exact root
// identity, not server identity or worker rollout. Model TestMain itself may
// start DB tests, so do not run before the isolated qualification gate.
func TestScopedChatRecoveryRequiresExactOrdinaryRootAndNativePool(t *testing.T) {
	previousType, previousDB := common.MainDatabaseType(), DB
	t.Cleanup(func() {
		common.SetMainDatabaseType(previousType)
		DB = previousDB
	})
	common.SetMainDatabaseType(common.DatabaseTypePostgreSQL)
	rootPool := &sql.DB{}
	root := &gorm.DB{Config: &gorm.Config{ConnPool: rootPool, Dialector: postgres.New(postgres.Config{}), NamingStrategy: schema.NamingStrategy{}},
		Statement: &gorm.Statement{ConnPool: rootPool, Context: context.Background()}}
	DB = root
	store := &ScopedChatClaimStore{db: root}
	require.Same(t, rootPool, store.mainRecoveryPool())

	otherRoot := &gorm.DB{Config: root.Config, Statement: root.Statement}
	DB = otherRoot
	require.Nil(t, store.mainRecoveryPool(), "same sql.DB on another GORM root is not the configured writer")
	DB = root
	root.Statement.ConnPool = &sql.DB{}
	require.Nil(t, store.mainRecoveryPool(), "root config and prepared statement pool may not disagree")
	root.Statement.ConnPool = rootPool
	root.NamingStrategy = schema.NamingStrategy{TablePrefix: "other_"}
	require.Nil(t, store.mainRecoveryPool())
	root.NamingStrategy = schema.NamingStrategy{}
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	require.Nil(t, store.mainRecoveryPool(), "legacy helper mode may not disagree with the native store")
	common.SetMainDatabaseType(common.DatabaseTypePostgreSQL)

	require.Same(t, rootPool, store.mainRecoveryOpenerPool(root))
	qualified, err := store.qualifyMainRecoveryTx(root, rootPool)
	require.NoError(t, err)
	require.Nil(t, qualified, "the pool root is not its own guarded native transaction")

	foreignConfig := *root.Config
	foreignConfig.ConnPool = &sql.DB{}
	foreignOpener := &gorm.DB{Config: &foreignConfig, Statement: root.Statement}
	require.Nil(t, store.mainRecoveryOpenerPool(foreignOpener), "pre-Begin config pool must also match")
	foreignTx := &gorm.DB{Config: &foreignConfig, Statement: &gorm.Statement{ConnPool: &sql.Tx{}, Context: context.Background()}}
	qualified, err = store.qualifyMainRecoveryTx(foreignTx, rootPool)
	require.NoError(t, err)
	require.Nil(t, qualified, "foreign native-looking transaction refused before SQL")
	qualified, err = store.qualifyMainRecoveryTx(foreignTx, nil)
	require.NoError(t, err)
	require.Nil(t, qualified, "missing opener provenance refused before SQL")
}

func TestScopedChatUnqualifiedRecoveryRetainsUsageButCannotSettle(t *testing.T) {
	in := scopedChatSourceInput()
	claimed, err := prepareScopedChatClaim(in)
	require.NoError(t, err)
	usage := scopedChatTerminalUsage{ResponseDigest: sha256.Sum256([]byte("synthetic-no-transport")), PromptTokens: 5, CompletionTokens: 2, TotalTokens: 7}
	observed, err := planScopedChatObservation(claimed, in.Owner, usage)
	require.NoError(t, err)
	require.Positive(t, observed.ActualQuota)
	require.Empty(t, observed.ReviewReason)

	held := observed
	holdScopedChatUnqualifiedRecovery(&held)
	require.Equal(t, scopedChatRecoveryAuthorityUnqualified, held.ReviewReason)
	require.Equal(t, observed.ResponseDigest, held.ResponseDigest)
	require.Equal(t, observed.ActualQuota, held.ActualQuota, "diagnostic usage survives in journal, not executable as amount")
	state, actual, recovery := scopedChatObservationOwnerState(held)
	require.Equal(t, BillingDeliveryUnknown, state)
	require.Zero(t, actual)
	require.Empty(t, recovery)
	require.Contains(t, scopedChatSchemaFixture, scopedChatRecoveryAuthorityUnqualified)

	overflow := observed
	overflow.ReviewReason = "quota_domain_overflow"
	holdScopedChatUnqualifiedRecovery(&overflow)
	require.Equal(t, "quota_domain_overflow", overflow.ReviewReason, "retain original liability diagnosis")
}
