package model

import (
	"context"
	"fmt"
	"gorm.io/gorm"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func insertUsersForPaginationTest(t *testing.T, total int) {
	t.Helper()
	for id := 1; id <= total; id++ {
		user := &User{
			Id:          id,
			Username:    fmt.Sprintf("user%02d", id),
			Password:    "password123",
			DisplayName: fmt.Sprintf("User %02d", id),
			Email:       fmt.Sprintf("user%02d@example.com", id),
			Role:        common.RoleCommonUser,
			Status:      common.UserStatusEnabled,
			Group:       "default",
			AffCode:     fmt.Sprintf("aff%02d", id),
		}
		require.NoError(t, DB.Create(user).Error)
	}
}

func collectUserIDs(users []*User) []int {
	ids := make([]int, 0, len(users))
	for _, user := range users {
		ids = append(ids, user.Id)
	}
	return ids
}

func TestGetAllUsersSortsBeforePagination(t *testing.T) {
	truncateTables(t)
	insertUsersForPaginationTest(t, 42)

	pageOne, total, err := GetAllUsers(&common.PageInfo{Page: 1, PageSize: 20}, NewUserSortOptions("id", "asc"))
	require.NoError(t, err)
	assert.Equal(t, int64(42), total)
	assert.Equal(t, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}, collectUserIDs(pageOne))

	pageTwo, total, err := GetAllUsers(&common.PageInfo{Page: 2, PageSize: 20}, NewUserSortOptions("id", "asc"))
	require.NoError(t, err)
	assert.Equal(t, int64(42), total)
	assert.Equal(t, []int{21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40}, collectUserIDs(pageTwo))

	pageThree, total, err := GetAllUsers(&common.PageInfo{Page: 3, PageSize: 20}, NewUserSortOptions("id", "asc"))
	require.NoError(t, err)
	assert.Equal(t, int64(42), total)
	assert.Equal(t, []int{41, 42}, collectUserIDs(pageThree))
}

func TestSearchUsersSortsBeforePagination(t *testing.T) {
	truncateTables(t)
	insertUsersForPaginationTest(t, 42)

	users, total, err := SearchUsers("user", "", nil, nil, 20, 20, NewUserSortOptions("id", "asc"))
	require.NoError(t, err)
	assert.Equal(t, int64(42), total)
	assert.Equal(t, []int{21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40}, collectUserIDs(users))
}

func TestUserPageSnapshotAndFiltersPostgres(t *testing.T) {
	db := newUserBenefitConfigFixture(t)
	require.NoError(t, db.AutoMigrate(&User{}))
	insertUsersForPaginationTest(t, 3)
	require.NoError(t, db.Model(&User{}).Where("id=2").Updates(map[string]any{"group": "vip", "role": 10, "access_token": "private-fixture", "setting": "private-setting"}).Error)
	require.NoError(t, db.Delete(&User{Id: 3}).Error)
	order := NewUserSortOptions("id", "asc")
	role, status := 10, common.UserStatusEnabled
	for _, tc := range []struct {
		filter UserListFilter
		want   []int
	}{
		{UserListFilter{Keyword: "2", Group: "vip", Role: &role, Status: &status}, []int{2}},
		{UserListFilter{Keyword: "user%", Status: &status}, []int{1, 2}},
		{UserListFilter{Keyword: "user_", Status: common.GetPointer(-1)}, []int{3}},
		{UserListFilter{Keyword: "2", Group: "default"}, nil},
	} {
		rows, n, err := ListUsers(t.Context(), &tc.filter, 0, 10, order)
		require.NoError(t, err)
		require.Len(t, rows, len(tc.want))
		assert.EqualValues(t, len(tc.want), n)
		for i, u := range rows {
			assert.Equal(t, tc.want[i], u.Id)
			assert.Empty(t, u.Password)
			assert.Nil(t, u.AccessToken)
			assert.Empty(t, u.Setting)
		}
	}
	once := true
	cb := db.Callback().Query()
	require.NoError(t, cb.After("gorm:query").Register("test:user-page-writer", func(tx *gorm.DB) {
		if once && tx.Statement.Table == "users" {
			once = false
			require.NoError(t, db.Transaction(func(writer *gorm.DB) error {
				if err := writer.Unscoped().Delete(&User{Id: 3}).Error; err != nil {
					return err
				}
				return writer.Create(&[]User{{Id: 4, Username: "committed4", AffCode: "aff04"}, {Id: 5, Username: "committed5", AffCode: "aff05"}}).Error
			}))
		}
	}))
	t.Cleanup(func() { require.NoError(t, cb.Remove("test:user-page-writer")) })
	rows, n, err := ListUsers(t.Context(), nil, 2, 1, order)
	require.NoError(t, err)
	assert.Equal(t, []int{3}, collectUserIDs(rows))
	assert.EqualValues(t, 3, n)
	rows, n, err = ListUsers(t.Context(), nil, 50, 1, order)
	require.NoError(t, err)
	assert.Empty(t, rows)
	assert.EqualValues(t, 4, n)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	rows, n, err = ListUsers(ctx, nil, 0, 10, order)
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, rows)
	assert.Zero(t, n)
}
