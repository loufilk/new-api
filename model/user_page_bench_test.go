package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// Compare whole model calls with the same contacts, filters and page sizes.
func BenchmarkAdminUserPagePostgres(b *testing.B) {
	db := newUserBenefitConfigFixture(b)
	require.NoError(b, db.AutoMigrate(&User{}))
	require.NoError(b, db.Exec(`INSERT INTO users (id, username, password, aff_code, display_name) SELECT i,'acct-'||i,'','ref-'||i,CASE WHEN i=12345 THEN 'unique-result' ELSE 'ordinary' END FROM generate_series(1,40000) i`).Error)
	require.NoError(b, db.Exec("ANALYZE users").Error)
	b.Run("full_page", func(b *testing.B) {
		page := &common.PageInfo{Page: 1, PageSize: 20}
		for b.Loop() {
			rows, total, err := GetAllUsers(page)
			if err != nil || total != 40000 || len(rows) != 20 {
				b.Fatalf("unexpected page: %d/%d %v", len(rows), total, err)
			}
		}
	})
	for _, tc := range []struct {
		name, keyword    string
		offset, n, total int
	}{
		{"one_match", "unique-result", 0, 1, 1}, {"no_match", "missing-result", 0, 0, 0}, {"past_last", "unique-result", 20, 0, 1},
	} {
		b.Run(tc.name, func(b *testing.B) {
			for b.Loop() {
				rows, total, err := SearchUsers(tc.keyword, "", nil, nil, tc.offset, 20)
				if err != nil || total != int64(tc.total) || len(rows) != tc.n {
					b.Fatalf("unexpected page: %d/%d %v", len(rows), total, err)
				}
			}
		})
	}
}
