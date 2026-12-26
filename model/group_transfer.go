package model

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const groupSuccessorOptionKey = "GroupCatalogSuccessors"

const (
	TransferPending   = "pending"
	TransferApplied   = "applied"
	TransferConfirmed = "confirmed"
	TransferDeclined  = "declined"
)

var ErrTransferChanged = errors.New("The replacement group or price changed. Review it again.")

// GroupKeyTransfer is the durable audit and, when a higher price requires
// consent, an outbox item. It never contains a key, its hash, or an address.
type GroupKeyTransfer struct {
	ID             int64    `json:"id" gorm:"primaryKey"`
	TokenID        int      `json:"token_id" gorm:"not null;index"`
	UserID         int      `json:"user_id" gorm:"not null;index"`
	ActorID        int      `json:"actor_id" gorm:"not null"`
	SourceGroup    string   `json:"group" gorm:"size:128;not null;index"`
	Successor      string   `json:"successor" gorm:"size:128;not null"`
	OriginalRatio  float64  `json:"original_ratio" gorm:"not null"`
	TargetRatio    float64  `json:"target_ratio" gorm:"not null"`
	ConfirmedRatio *float64 `json:"confirmed_ratio,omitempty"`
	State          string   `json:"state" gorm:"size:16;not null"`
	CreatedAt      int64    `json:"created_at" gorm:"autoCreateTime"`
	DecidedAt      int64    `json:"decided_at,omitempty"`
	MailStatus     string   `json:"mail_status" gorm:"size:24;index:idx_group_transfer_mail,priority:1"`
	MailAttempts   int      `json:"mail_attempts"`
	NextMailAt     int64    `json:"-" gorm:"index:idx_group_transfer_mail,priority:2"`
}

type GroupTransferResult struct {
	Revision int64 `json:"revision"`
	Applied  int   `json:"applied"`
	Pending  int   `json:"pending"`
	Skipped  int   `json:"skipped"`
	Preview  bool  `json:"preview"`
}

func readSuccessors(db *gorm.DB) (map[string]string, error) {
	var row Option
	if err := db.Where(&Option{Key: groupSuccessorOptionKey}).Limit(1).Find(&row).Error; err != nil {
		return nil, err
	}
	result := map[string]string{}
	if err := decodeGroupOption(row.Value, &result); err != nil || result == nil {
		return nil, ErrInvalidGroupSettings
	}
	return result, nil
}

func reconcileSuccessorsTx(tx *gorm.DB, mappings []GroupRenameMapping, ratios map[string]float64) error {
	old, err := readSuccessors(tx)
	if err != nil || len(old) == 0 {
		return err
	}
	rename := map[string]string{}
	for _, m := range mappings {
		rename[m.From] = m.To
	}
	next := make(map[string]string, len(old))
	for group, target := range old {
		if n, ok := rename[group]; ok {
			group = n
		}
		if n, ok := rename[target]; ok {
			target = n
		}
		_, sourceOK := ratios[group]
		_, targetOK := ratios[target]
		if sourceOK && targetOK {
			next[group] = target
		}
	}
	if maps.Equal(next, old) {
		return nil
	}
	return writeGroupCatalogSidecarTx(tx, groupSuccessorOptionKey, next)
}

type transferPolicy struct {
	rates      map[string]float64
	overrides  map[string]map[string]float64
	visible    map[string]string
	exceptions map[string]map[string]string
	exclusive  map[string]bool
}

// Use the locked options, not a node's possibly stale price or grant cache.
func loadTransferPolicyTx(tx *gorm.DB) (transferPolicy, error) {
	var p transferPolicy
	keys := []string{"GroupRatio", "GroupGroupRatio", "group_ratio_setting.group_ratio", "group_ratio_setting.group_group_ratio", "UserUsableGroups", "group_ratio_setting.group_special_usable_group"}
	var rows []Option
	if err := tx.Where(map[string]any{"key": keys}).Find(&rows).Error; err != nil {
		return p, err
	}
	values := map[string]string{}
	for _, key := range keys {
		if canonicalGroupOptionKey(key) == key {
			values[key] = groupRenameMemoryOptionValue(key)
		}
	}
	persisted := map[string]string{}
	for _, row := range rows {
		persisted[row.Key] = row.Value
	}
	if err := validateGroupOptionAliases(persisted, nil); err != nil {
		return p, err
	}
	for _, row := range rows {
		values[canonicalGroupOptionKey(row.Key)] = row.Value
	}
	if ratio_setting.CheckGroupRatio(values["GroupRatio"]) != nil || ratio_setting.CheckGroupGroupRatio(values["GroupGroupRatio"]) != nil ||
		common.UnmarshalJsonStr(values["GroupRatio"], &p.rates) != nil || common.UnmarshalJsonStr(values["GroupGroupRatio"], &p.overrides) != nil ||
		common.UnmarshalJsonStr(values["UserUsableGroups"], &p.visible) != nil || decodeGroupOption(values["group_ratio_setting.group_special_usable_group"], &p.exceptions) != nil {
		return p, ErrInvalidGroupSettings
	}
	catalog, err := readGroupCatalogTx(tx)
	if err != nil {
		return p, err
	}
	p.exclusive = map[string]bool{}
	for k, v := range catalog {
		p.exclusive[k] = v.Exclusive
	}
	return p, nil
}

func (p transferPolicy) eligible(tx *gorm.DB, user User, target string) (bool, error) {
	if user.Status != common.UserStatusEnabled {
		return false, nil
	}
	if _, ok := p.rates[target]; !ok {
		return false, nil
	}
	if p.exclusive[target] {
		var n int64
		err := tx.Model(&UserGroupEntitlement{}).Where("user_id = ? AND group_name = ?", user.Id, target).Count(&n).Error
		return n > 0, err
	}
	if user.Group == target {
		return true, nil
	}
	rules := p.exceptions[user.Group]
	if _, denied := rules["-:"+target]; denied {
		return false, nil
	}
	_, listed := p.visible[target]
	_, add := rules["+:"+target]
	_, direct := rules[target]
	return listed || add || direct, nil
}

func (p transferPolicy) ratesForUser(tx *gorm.DB, user User, from, to string) (float64, float64, error) {
	policy := UserGroupPricing{UserID: user.Id}
	if UserGroupPricingEnabled() {
		if err := tx.Where("user_id = ?", user.Id).Limit(1).Find(&policy).Error; err != nil {
			return 0, 0, err
		}
		if err := policy.decodeRatios(); err != nil {
			return 0, 0, err
		}
	}
	resolve := func(group string) float64 {
		if v, ok := policy.Ratios[group]; ok {
			return v
		}
		if v, ok := p.overrides[user.Group][group]; ok {
			return v
		}
		return p.rates[group]
	}
	return resolve(from), resolve(to), nil
}

func successorAvailable(tx *gorm.DB, group string) (bool, error) {
	var row struct{ ChannelID int }
	q := tx.Table("abilities").Select("abilities.channel_id").Joins("JOIN channels ON channels.id = abilities.channel_id").
		Where(clause.Eq{Column: clause.Column{Table: "abilities", Name: "group"}, Value: group}).
		Where("abilities.enabled = ? AND channels.status = ? AND channels.type <> ?", true, common.ChannelStatusEnabled, constant.ChannelTypeRetiredCline).Limit(1).Find(&row)
	return q.RowsAffected > 0, q.Error
}

// SetGroupSuccessor moves only explicitly opted-in single-group keys. A
// higher-priced destination keeps the old group and disables ingress until
// the owner approves a fresh quote. Preview never writes or fences a key.
func SetGroupSuccessor(ctx context.Context, identity AuthSessionIdentity, revision int64, group, target string, preview bool) (GroupTransferResult, error) {
	result := GroupTransferResult{Revision: revision, Preview: preview}
	if revision < 0 || !validPersonalGroupName(group) || target == group || target != "" && !validPersonalGroupName(target) {
		return result, ErrInvalidGroupSettings
	}
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockGroupNamespace(tx); err != nil {
			return err
		}
		if err := authorizeGroupRenameTx(tx, &identity); err != nil {
			return err
		}
		if err := validateGroupConfigVersionTx(tx, &revision); err != nil {
			return err
		}
		if err := requireBillingLaneV1NamespaceDrainedTx(tx); err != nil {
			return err
		}
		policy, err := loadTransferPolicyTx(tx)
		if err != nil {
			return err
		}
		if _, ok := policy.rates[group]; !ok {
			return ErrGroupMissing
		}
		next, err := readSuccessors(tx)
		if err != nil {
			return err
		}
		if target == "" {
			delete(next, group)
		} else {
			if _, ok := policy.rates[target]; !ok {
				return ErrGroupMissing
			}
			ok, err := successorAvailable(tx, target)
			if err != nil {
				return err
			}
			if !ok {
				return ErrInvalidGroupSettings
			}
			next[group] = target
			seen := map[string]bool{}
			for name := group; name != ""; name = next[name] {
				if seen[name] {
					return ErrInvalidGroupSettings
				}
				seen[name] = true
			}
			if err := transferConsentingKeysTx(tx, identity.UserID, policy, group, target, &result); err != nil {
				return err
			}
		}
		if preview {
			return nil
		}
		if err := writeGroupCatalogSidecarTx(tx, groupSuccessorOptionKey, next); err != nil {
			return err
		}
		result.Revision, err = bumpGroupConfigVersionTx(tx)
		return err
	})
	if err != nil {
		return GroupTransferResult{}, err
	}
	if !preview {
		commitGroupCatalogVersion(result.Revision)
	}
	return result, nil
}

func transferConsentingKeysTx(tx *gorm.DB, actor int, policy transferPolicy, group, target string, result *GroupTransferResult) error {
	var users []int
	if err := tx.Model(&Token{}).Where(map[string]any{"group": group, "auto_transfer": true, "status": common.TokenStatusEnabled, "pending_transfer_id": 0}).Distinct("user_id").Pluck("user_id", &users).Error; err != nil {
		return err
	}
	slices.Sort(users)
	now := common.GetTimestamp()
	for _, id := range users {
		var user User
		lookup := lockForUpdate(tx).Select("id", "group", "status").Where("id = ?", id).Limit(1).Find(&user)
		if lookup.Error != nil {
			return lookup.Error
		}
		var tokens []Token
		if err := lockForUpdate(tx).Where(map[string]any{"user_id": id, "group": group, "auto_transfer": true, "status": common.TokenStatusEnabled, "pending_transfer_id": 0}).Order("id").Find(&tokens).Error; err != nil {
			return err
		}
		allowed, err := policy.eligible(tx, user, target)
		if err != nil {
			return err
		}
		if !allowed {
			result.Skipped += len(tokens)
			continue
		}
		oldRate, newRate, err := policy.ratesForUser(tx, user, group, target)
		if err != nil {
			return err
		}
		for _, token := range tokens {
			if token.SmartRouting || token.AutoGroups != "" && token.AutoGroups != "[]" || token.EffectiveStatus(now) != common.TokenStatusEnabled {
				result.Skipped++
				continue
			}
			record := GroupKeyTransfer{UserID: id, TokenID: token.Id, ActorID: actor, SourceGroup: group, Successor: target, OriginalRatio: oldRate, TargetRatio: newRate, State: TransferApplied}
			if newRate > oldRate {
				record.State = TransferPending
				record.MailStatus = "queued"
				record.NextMailAt = now
				result.Pending++
			} else {
				result.Applied++
			}
			if result.Preview {
				continue
			}
			if err := tx.Create(&record).Error; err != nil {
				return err
			}
			if err := advanceTokenPermissionRevisionTx(tx, token.Id); err != nil {
				return err
			}
			fields := map[string]any{"group": target}
			if record.State == TransferPending {
				fields = map[string]any{"status": common.TokenStatusDisabled, "pending_transfer_id": record.ID}
			}
			if err := tx.Model(&Token{}).Where("id = ? AND user_id = ?", token.Id, id).Updates(fields).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func ListGroupTransfers(ctx context.Context, group string, before int64) ([]GroupKeyTransfer, error) {
	rows := []GroupKeyTransfer{}
	tx := DB.WithContext(ctx)
	if group != "" {
		tx = tx.Where("source_group = ?", group)
	}
	if before > 0 {
		tx = tx.Where("id < ?", before)
	}
	err := tx.Order("id DESC").Limit(100).Find(&rows).Error
	return rows, err
}
