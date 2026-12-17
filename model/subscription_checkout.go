package model

import (
	"errors"
	"reflect"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// Count open promises as well as grants. All production callers hold the
// namespace and user locks. A local timeout is not proof of provider expiry.
func subscriptionCapacityTx(tx *gorm.DB, userID int, plan *SubscriptionPlan) error {
	if plan.MaxPurchasePerUser <= 0 {
		return nil
	}
	var grants, pending int64
	if err := tx.Model(&UserSubscription{}).Where("user_id = ? AND plan_id = ?", userID, plan.Id).Count(&grants).Error; err != nil {
		return err
	}
	if err := tx.Model(&SubscriptionOrder{}).Where("user_id = ? AND plan_id = ? AND status = ?", userID, plan.Id, common.TopUpStatusPending).Count(&pending).Error; err != nil {
		return err
	}
	if grants+pending >= int64(plan.MaxPurchasePerUser) {
		return common.NewMessage("Purchase limit for this plan has been reached")
	}
	return nil
}

// ReserveForCheckout persists the promise before any external checkout call.
func (o *SubscriptionOrder) ReserveForCheckout(plan *SubscriptionPlan) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		return o.ReserveForCheckoutTx(tx, plan)
	})
}

// ReserveForCheckoutTx also lets the provider pin its own order binding atomically.
func (o *SubscriptionOrder) ReserveForCheckoutTx(tx *gorm.DB, quoted *SubscriptionPlan) error {
	if o == nil || tx == nil || quoted == nil || o.Id != 0 || o.TradeNo == "" || o.UserId <= 0 ||
		o.PlanId <= 0 || o.PlanId != quoted.Id || o.Status != common.TopUpStatusPending || o.PaymentProvider == "" {
		return errors.New("invalid subscription checkout")
	}
	if err := lockGroupNamespace(tx); err != nil {
		return err
	}
	var current SubscriptionPlan
	if err := lockForUpdate(tx).First(&current, o.PlanId).Error; err != nil {
		return err
	}
	q := *quoted
	q.NormalizeDefaults()
	current.NormalizeDefaults()
	// Do not trust a cached plan, even when two edits share a timestamp.
	if !current.Enabled || current.PriceAmount != o.Money || !reflect.DeepEqual(q, current) {
		return errors.New("subscription plan changed; refresh before checkout")
	}
	if _, err := calcPlanEndTime(time.Now(), &current); err != nil {
		return err
	}
	if current.UpgradeGroup != "" || current.DowngradeGroup != "" {
		if err := validateConfiguredGroupNamesForWriteTx(tx, current.UpgradeGroup, current.DowngradeGroup); err != nil {
			return err
		}
	}
	if err := lockForUpdate(tx).Select("id").First(&User{}, o.UserId).Error; err != nil {
		return err
	}
	if err := subscriptionCapacityTx(tx, o.UserId, &current); err != nil {
		return err
	}
	data, err := common.Marshal(current)
	if err != nil {
		return err
	}
	o.PlanSnapshot = string(data)
	if o.CreateTime == 0 {
		o.CreateTime = common.GetTimestamp()
	}
	return tx.Create(o).Error
}

// A later plan edit must not change a paid grant. Resolve only recorded
// renames, under the namespace lock. Ambiguous group reuse needs review.
func (o *SubscriptionOrder) grantPlanTx(tx *gorm.DB) (*SubscriptionPlan, error) {
	if o.PlanSnapshot == "" {
		// Pre-upgrade orders have no purchase-time evidence. Preserve the
		// legacy path, subject to reconciling outstanding orders at cutover.
		return getSubscriptionPlanByIdTx(tx, o.PlanId)
	}
	var plan SubscriptionPlan
	if common.UnmarshalJsonStr(o.PlanSnapshot, &plan) != nil || plan.Id != o.PlanId ||
		!plan.Enabled || plan.PriceAmount != o.Money || plan.AllowWalletOverflow == nil {
		return nil, errors.New("invalid subscription checkout snapshot")
	}
	if plan.UpgradeGroup != "" || plan.DowngradeGroup != "" {
		aliases, err := loadGroupRenameAliasesTx(tx)
		if err != nil {
			return nil, err
		}
		configured, err := loadConfiguredGroupNamesTx(tx)
		if err != nil {
			return nil, err
		}
		for _, group := range []*string{&plan.UpgradeGroup, &plan.DowngradeGroup} {
			name := strings.TrimSpace(*group)
			if name == "" {
				continue
			}
			if target, ok := aliases[name]; ok {
				if _, reused := configured[name]; reused || target == "" {
					return nil, ErrGroupReferenceRenamed
				}
				*group = target
			}
			if _, ok := configured[*group]; !ok {
				return nil, ErrGroupReferenceRenamed
			}
		}
	}
	// Capacity was reserved while holding the user lock; this transaction
	// replaces that pending promise with exactly one grant.
	plan.MaxPurchasePerUser = 0
	return &plan, nil
}

func (sub *UserSubscription) resetTerms(plan *SubscriptionPlan) *SubscriptionPlan {
	if sub.PurchasedResetPeriod == "" {
		return plan
	}
	p := *plan
	p.QuotaResetPeriod, p.QuotaResetCustomSeconds = sub.PurchasedResetPeriod, sub.PurchasedResetCustomSeconds
	return &p
}
