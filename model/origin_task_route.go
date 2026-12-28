package model

import (
	"context"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm/clause"
)

// EnabledGroupsForOriginChannel reads only current authorization facts from
// the primary, not credentials or historical channel snapshots.
func EnabledGroupsForOriginChannel(ctx context.Context, id int, name string, groups []string) ([]string, error) {
	if id <= 0 || name == "" || len(groups) == 0 {
		return nil, nil
	}
	names := []string{name}
	if match := ratio_setting.RoutingMatchModelName(name); match != "" && match != name {
		names = append(names, match)
	}
	var result []string
	// Let GORM resolve both physical names, including any table prefix.
	// The live channel and its abilities must still be checked in one read.
	db := DB.WithContext(ctx)
	enabled := db.Model(&Channel{}).Select("id").Where("id = ? AND status = ?", id, common.ChannelStatusEnabled)
	col := db.Statement.Quote(clause.Column{Name: "group"})
	err := db.Model(&Ability{}).Where("channel_id = (?) AND enabled = ?", enabled, true).
		Where("model IN ? AND "+col+" IN ?", names, groups).Distinct().Pluck("group", &result).Error
	return result, err
}
