package model

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/constant"
)

// PublishedLine is the common approved projection for models and health.
// Group and sampling metadata are never serializable public fields.
type PublishedLine struct {
	ID                  string   `json:"id"`
	Label               string   `json:"label"`
	Ratio               float64  `json:"ratio"`
	SortOrder           int      `json:"sort_order,omitempty"`
	Badges              []string `json:"badges,omitempty"`
	RepresentativeModel string   `json:"representative_model,omitempty"`
	IsNew               bool     `json:"is_new,omitempty"`
	PreviousRatio       *float64 `json:"previous_ratio,omitempty"`
	Group               string   `json:"-"`
	PublishHealth       bool     `json:"-"`
	ObservedSince       int64    `json:"-"`
	Vendor              string   `json:"-"`
}

type PublicLineModelSupport struct {
	ModelName    string                             `json:"model_name"`
	LineIDs      []string                           `json:"public_line_ids"`
	EndpointType map[string][]constant.EndpointType `json:"supported_endpoint_types_by_public_line"`
}

type PublishedModelCatalog struct {
	Lines  []PublishedLine          `json:"public_lines"`
	Models []PublicLineModelSupport `json:"models"`
}

func BuildPublishedModelCatalog(ctx context.Context, revision int64, configured map[string]PublicModelLineRecord) (PublishedModelCatalog, error) {
	result := PublishedModelCatalog{Lines: []PublishedLine{}, Models: []PublicLineModelSupport{}}
	ratios := LivePublicModelLineGroups(configured)
	if len(ratios) == 0 {
		return result, nil
	}
	aliases := make(map[string]string, len(ratios))
	byID := make(map[string]string, len(ratios))
	rateScopes := make(map[string]bool, len(ratios))
	groups := make([]string, 0, len(ratios))
	for group := range ratios {
		id := configured[group].ID
		aliases[group], byID[id], rateScopes[group] = id, group, true
		groups = append(groups, group)
	}
	liveModels, err := LivePublicLineModelMembership(ctx, groups)
	if err != nil || len(liveModels) == 0 {
		return result, err
	}
	snapshot := GetPricingCatalogSnapshot()
	vendorLabels := make(map[int]string, len(snapshot.Vendors))
	for _, vendor := range snapshot.Vendors {
		vendorLabels[vendor.ID] = vendor.Name
	}
	active := make(map[string]bool, len(ratios))
	representatives := make(map[string]string, len(ratios))
	for _, row := range snapshot.Rows {
		if row.ModelName == "stealth/pixel-canary" {
			continue
		}
		_, protocols := row.ProjectEndpointGroups(aliases)
		membership := make([]string, 0, len(protocols))
		for id, kinds := range protocols {
			group := byID[id]
			if len(kinds) == 0 || !slices.Contains(row.EnableGroup, group) || !liveModels[group][row.ModelName] {
				delete(protocols, id)
				continue
			}
			membership = append(membership, id)
			active[group] = true
			if configured[group].RepresentativeModel == row.ModelName {
				representatives[group] = vendorLabels[row.VendorID]
			}
		}
		if len(membership) > 0 {
			slices.Sort(membership)
			result.Models = append(result.Models, PublicLineModelSupport{row.ModelName, membership, protocols})
		}
	}
	activity, _ := ProjectGroupMarketActivity(revision, rateScopes)
	now := time.Now().Unix()
	for group, ratio := range ratios {
		if !active[group] {
			continue
		}
		entry := configured[group]
		line := PublishedLine{
			ID: entry.ID, Label: entry.Label, Ratio: ratio, SortOrder: entry.SortOrder,
			Badges: slices.Clone(entry.Badges), Group: group,
			IsNew: entry.PublishedAt <= now && now-entry.PublishedAt < 7*24*60*60,
		}
		if vendor, ok := representatives[group]; ok {
			line.RepresentativeModel = entry.RepresentativeModel
			line.PublishHealth, line.ObservedSince, line.Vendor = entry.PublishHealth, entry.ObservedSince, vendor
		}
		market := activity[group]
		if market.RecentRateChange && market.RateChanges[0].EffectiveAt > entry.PublishedAt {
			line.PreviousRatio = market.RateChanges[0].OldRatio
		}
		result.Lines = append(result.Lines, line)
	}
	slices.SortFunc(result.Lines, func(a, b PublishedLine) int {
		if order := cmp.Compare(a.SortOrder, b.SortOrder); order != 0 {
			return order
		}
		return cmp.Compare(a.Label, b.Label)
	})
	return result, ctx.Err()
}

func ReadPublishedModelCatalog(ctx context.Context) (PublishedModelCatalog, error) {
	guard, err := BeginGroupConfigRead(ctx)
	if err != nil {
		return PublishedModelCatalog{}, err
	}
	defer guard.Close()
	configured, err := ReadPublicModelLineRecords(ctx)
	if err != nil {
		return PublishedModelCatalog{}, err
	}
	result, err := BuildPublishedModelCatalog(ctx, guard.Version, configured)
	if err != nil {
		return PublishedModelCatalog{}, err
	}
	err = guard.Finish()
	return result, err
}

func PublishedLines(ctx context.Context) ([]PublishedLine, error) {
	result, err := ReadPublishedModelCatalog(ctx)
	return result.Lines, err
}
