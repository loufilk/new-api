package model

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestTokenSearchFuzzyBoundaryPostgres(t *testing.T) {
	db := newUserBenefitConfigFixture(t)
	require.NoError(t, db.AutoMigrate(&Token{}))
	cfg := operation_setting.GetTokenSetting()
	old := cfg.MaxUserTokens
	cfg.MaxUserTokens = 2
	t.Cleanup(func() { cfg.MaxUserTokens = old })
	seed := func(id, owner, status int) {
		t.Helper()
		require.NoError(t, db.Create(&Token{Id: id, UserId: owner, Name: "match_key", Key: fmt.Sprintf("local-key-%d", id), Status: status, UnlimitedQuota: true}).Error)
	}
	seed(1, 4, common.TokenStatusEnabled)
	seed(2, 4, common.TokenStatusDisabled)
	seed(3, 8, common.TokenStatusEnabled)
	find := func(name, key string, states ...int) ([]*Token, int64, error) {
		return SearchUserTokens(4, name, key, 0, 2, states...)
	}
	rows, count, err := find("match_%", "", common.TokenStatusEnabled)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, 1, rows[0].Id)
	assert.EqualValues(t, 1, count)
	seed(4, 4, common.TokenStatusDisabled)
	_, _, err = find("match_%", "", common.TokenStatusEnabled)
	require.Error(t, err)
	rows, count, err = find("match_key", "")
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.EqualValues(t, 3, count)
	rows, count, err = find("", "sk-local-key-1")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.EqualValues(t, 1, count)
	rows, count, err = SearchUserTokens(4, "match_key", "sk-local-key-1", 1, 20)
	require.NoError(t, err)
	assert.Empty(t, rows)
	assert.EqualValues(t, 1, count)
	rows, count, err = SearchUserTokens(4, "wrong-name", "sk-local-key-1", 0, 20)
	require.NoError(t, err)
	assert.Empty(t, rows)
	assert.Zero(t, count)
	require.NoError(t, db.Delete(&Token{Id: 4}).Error)
	rows, count, err = find("match_%", "")
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.EqualValues(t, 2, count)
	// Grow the owner past the fuzzy threshold between admission and the page.
	// This request retains its original scope; the next one must see the increase.
	inserted := false
	callback := db.Callback().Query()
	require.NoError(t, callback.After("gorm:query").Register("test:token-page-insert", func(tx *gorm.DB) {
		if !inserted && tx.Statement.Table == "tokens" {
			inserted = true
			seed(5, 4, common.TokenStatusEnabled)
		}
	}))
	t.Cleanup(func() { require.NoError(t, callback.Remove("test:token-page-insert")) })
	rows, count, err = find("match_%", "")
	require.NoError(t, err)
	require.True(t, inserted)
	require.Len(t, rows, 2)
	assert.EqualValues(t, 2, count)
	assert.Equal(t, 2, rows[0].Id)
	_, _, err = find("match_%", "")
	require.Error(t, err)
}

func BenchmarkTokenSearchAllowancePostgres(b *testing.B) {
	db := newUserBenefitConfigFixture(b)
	require.NoError(b, db.AutoMigrate(&Token{}))
	require.NoError(b, db.Exec(`INSERT INTO tokens (user_id,key,name,unlimited_quota) SELECT 9,'local-'||i,'visible',true FROM generate_series(1,100000)i`).Error)
	require.NoError(b, db.Exec("ANALYZE tokens").Error)
	cfg := operation_setting.GetTokenSetting()
	old := cfg.MaxUserTokens
	cfg.MaxUserTokens = 1000
	b.Cleanup(func() { cfg.MaxUserTokens = old })
	b.Run("over_limit_fuzzy", func(b *testing.B) {
		for b.Loop() {
			_, _, err := SearchUserTokens(9, "vis%", "", 0, 20)
			if err == nil {
				b.Fatal("quota check missing")
			}
		}
	})
	b.Run("exact_key", func(b *testing.B) {
		for b.Loop() {
			rows, n, err := SearchUserTokens(9, "", "sk-local-123", 0, 20)
			if err != nil || n != 1 || len(rows) != 1 {
				b.Fatal("unexpected exact result", err)
			}
		}
	})
}
