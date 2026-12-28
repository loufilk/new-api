package model

import (
	"context"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type PersonalRateChange struct {
	Group string
	Ratio *float64
}

// Groups replaces the account's grants only when the list is non-nil. Rates
// always patch individual entries so unseen or inactive rules survive.
type GroupAccountUpdate struct {
	Revision        *int64
	Groups          []string
	PricingRevision int64
	Rates           []PersonalRateChange
	RequestID       string
}

type GroupAccountResult struct {
	UserGroupEntitlementsSnapshot
	Pricing *UserGroupPricing
}

// SaveGroupAccount is also the transaction boundary for the single-purpose
// legacy endpoints. The old rate-only endpoint has no catalog revision.
func SaveGroupAccount(ctx context.Context, identity AuthSessionIdentity, userID int, change GroupAccountUpdate) (*GroupAccountResult, error) {
	if !common.IM21RolloutActive() {
		return nil, common.ErrIM21RolloutLocked
	}
	if ctx == nil {
		ctx = context.Background()
	}
	grants := change.Groups != nil
	rates := len(change.Rates) > 0
	if !grants && !rates || change.Revision != nil && *change.Revision < 0 {
		return nil, ErrInvalidGroupCatalog
	}
	var result GroupAccountResult
	if change.Revision != nil {
		result.Revision = *change.Revision
	}
	if grants {
		if change.Revision == nil || userID <= 0 || len(change.Groups) > 200 {
			return nil, ErrInvalidGroupCatalog
		}
		result.Groups = slices.Clone(change.Groups)
		slices.Sort(result.Groups)
		if len(slices.Compact(slices.Clone(result.Groups))) != len(result.Groups) {
			return nil, ErrInvalidGroupCatalog
		}
	}
	if rates {
		if identity.UserID <= 0 {
			return nil, ErrUserGroupPricingPermission
		}
		if userID <= 0 || change.PricingRevision < 0 || len(change.Rates) > 200 || !validCallInterceptionMetadata(change.RequestID, 128) {
			return nil, ErrUserGroupPricingInvalid
		}
		seen := make(map[string]bool, len(change.Rates))
		for _, rate := range change.Rates {
			if !validPersonalGroupName(rate.Group) || seen[rate.Group] || rate.Ratio != nil && !validPersonalGroupRatio(*rate.Ratio) {
				return nil, ErrUserGroupPricingInvalid
			}
			seen[rate.Group] = true
		}
	}
	if DB == nil {
		return nil, ErrUserGroupPricingUnavailable
	}
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Match the lock order of group renames. Validate the live identity after
		// waiting for the namespace lock and before changing either policy.
		if err := lockGroupNamespace(tx); err != nil {
			return err
		}
		if err := requireBillingLaneV1NamespaceDrainedTx(tx); err != nil {
			return err
		}
		if err := authorizeGroupRenameTx(tx, &identity); err != nil {
			if !grants {
				return ErrUserGroupPricingPermission
			}
			return err
		}
		if err := validateGroupConfigVersionTx(tx, change.Revision); err != nil {
			return err
		}
		var user User
		if err := lockForUpdate(tx).Select("id").First(&user, userID).Error; err != nil {
			return err
		}
		configured, err := groupRatioKeysTx(tx)
		if err != nil {
			return err
		}
		if grants {
			if err := replaceUserGroupEntitlementsTx(tx, userID, result.Groups, configured, &result.Revision); err != nil {
				return err
			}
		}
		if !rates {
			return nil
		}
		result.Pricing = &UserGroupPricing{}
		return updatePersonalRatesTx(tx, identity.UserID, userID, configured, change.PricingRevision, change.Rates, change.RequestID, result.Pricing)
	})
	if err != nil {
		return nil, err
	}
	// A stale price revision or audit failure also rolls back the entitlement
	// row and the catalog version. Never publish changes before the commit.
	if rates {
		speedGroupPricingCache.invalidate()
	}
	if grants && result.Revision != *change.Revision {
		speedGroupEntitlementsCache.invalidate()
		commitGroupCatalogVersion(result.Revision)
	}
	return &result, nil
}
