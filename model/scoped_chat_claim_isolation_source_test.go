package model

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestScopedChatWriterExpectationRejectsUnpinnedIdentity(t *testing.T) {
	base := scopedChatWriterExpectation{systemID: "18446744073709551615", databaseOID: 3, loginOID: 4,
		ownerOID: 5, generation: 1, nonce: sha256.Sum256([]byte("owned isolated bootstrap"))}
	require.True(t, base.valid())
	for _, tc := range []struct {
		name string
		edit func(*scopedChatWriterExpectation)
	}{
		{"empty system ID", func(e *scopedChatWriterExpectation) { e.systemID = "" }},
		{"zero system ID", func(e *scopedChatWriterExpectation) { e.systemID = "0" }},
		{"noncanonical system ID", func(e *scopedChatWriterExpectation) { e.systemID = "01" }},
		{"oversize system ID", func(e *scopedChatWriterExpectation) { e.systemID = "18446744073709551616" }},
		{"missing database", func(e *scopedChatWriterExpectation) { e.databaseOID = 0 }},
		{"oversize role", func(e *scopedChatWriterExpectation) { e.loginOID = math.MaxUint32 + 1 }},
		{"runtime owns policy", func(e *scopedChatWriterExpectation) { e.ownerOID = e.loginOID }},
		{"missing generation", func(e *scopedChatWriterExpectation) { e.generation = 0 }},
		{"missing incarnation", func(e *scopedChatWriterExpectation) { e.nonce = [sha256.Size]byte{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := base
			tc.edit(&e)
			assert.False(t, e.valid())
		})
	}
}

func TestScopedChatWriterFactoryHasNoDefaultAuthority(t *testing.T) {
	expected := scopedChatWriterExpectation{systemID: "1234", databaseOID: 3, loginOID: 4,
		ownerOID: 5, generation: 1, nonce: sha256.Sum256([]byte("fixture"))}
	for _, db := range []*gorm.DB{nil, {}, {Config: &gorm.Config{DryRun: true}}} {
		store, err := newScopedChatClaimStoreForIsolatedWriter(t.Context(), db, expected)
		require.ErrorIs(t, err, ErrScopedChatWriterGuard)
		assert.Nil(t, store.db)
		assert.Nil(t, store.checkTx)
		assert.Nil(t, store.writerAlive)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	store, err := newScopedChatClaimStoreForIsolatedWriter(ctx, nil, expected)
	require.ErrorIs(t, err, ErrScopedChatWriterGuard)
	assert.Nil(t, store.db)
	assert.Nil(t, store.writerAlive)
	assert.ErrorIs(t, checkScopedChatWriterTx(ctx, nil, expected), ErrScopedChatWriterGuard)
	assert.ErrorIs(t, checkScopedChatWriterTx(t.Context(), &gorm.DB{}, expected), ErrScopedChatWriterGuard)
}

func TestScopedChatWriterExpectationDoesNotPrintIdentity(t *testing.T) {
	e := scopedChatWriterExpectation{systemID: "123456789012345", databaseOID: 431,
		loginOID: 432, ownerOID: 433, generation: 44, nonce: sha256.Sum256([]byte("scope"))}
	for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		assert.Equal(t, "<scoped Chat writer expectation>", fmt.Sprintf(format, e))
	}
}

// These assertions pin defensive source contracts only. They neither provision
// a database nor demonstrate effective grants, definer behavior or writer drain.
func TestScopedChatWriterSQLUsesCatalogTypesAndOperators(t *testing.T) {
	require.Contains(t, scopedChatWriterGuardBody, "actual_login pg_catalog.oid;")
	require.Contains(t, scopedChatWriterGuardBody, "c.system_identifier::pg_catalog.text")
	require.Contains(t, scopedChatWriterCatalogCheck, "ARRAY['search_path=pg_catalog, pg_temp']::pg_catalog.text[]")
	require.Contains(t, scopedChatWriterCatalogCheck, "require_writer(pg_catalog.int8,pg_catalog.text)")

	// Quoted SQL strings are data; every remaining comparison must explicitly
	// choose a catalog operator, independent of a borrowed session search_path.
	withoutStrings := regexp.MustCompile(`'(?:[^']|'')*'`).ReplaceAllString(scopedChatWriterCatalogCheck, "")
	withoutOperators := regexp.MustCompile(`OPERATOR\(pg_catalog\.[<>=]+\)`).ReplaceAllString(withoutStrings, "")
	assert.NotRegexp(t, `[<>=]`, withoutOperators)
	assert.NotRegexp(t, `::(?:text|oid|bigint|aclitem)\b`, withoutOperators)
	assert.NotRegexp(t, `\b(?:IN|ANY)\s*\(`, withoutOperators)
}

func TestScopedChatWriterControlACLRejectsMembersAndNonOwnerGrants(t *testing.T) {
	for _, fragment := range []string{
		"m.member OPERATOR(pg_catalog.=) a.oid",
		"m.member OPERATOR(pg_catalog.=) o.oid",
		"m.roleid OPERATOR(pg_catalog.=) a.oid",
		"m.roleid OPERATOR(pg_catalog.=) o.oid",
		"d.datdba OPERATOR(pg_catalog.<>) a.oid",
		"d.datdba OPERATOR(pg_catalog.<>) o.oid",
		"c.relpersistence OPERATOR(pg_catalog.=) 'p'",
		"pg_catalog.aclexplode(COALESCE(c.relacl, pg_catalog.acldefault('r', c.relowner)))",
		"pg_catalog.aclexplode(COALESCE(col.attacl, ARRAY[]::pg_catalog.aclitem[]))",
		"col.attrelid OPERATOR(pg_catalog.=) c.oid",
		"x.grantee OPERATOR(pg_catalog.<>) o.oid",
		"'SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN'",
		"pg_catalog.has_any_column_privilege(a.oid, c.oid, 'SELECT,INSERT,UPDATE,REFERENCES')",
	} {
		assert.Contains(t, scopedChatWriterCatalogCheck, fragment)
	}
}
