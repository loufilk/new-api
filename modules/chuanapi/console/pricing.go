package console

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
)

// pricingVersion identifies the anonymous catalogue projection. Published
// marketing snapshots compare it, so keep it stable across handler moves.
const pricingVersion = "public-catalog-v2"

// publicCatalogModel is the shared allowlist for every anonymous model catalog.
// Operator notes, routing identities, plugin identities and future host fields
// must be explicitly reviewed before they can become public.
type publicCatalogModel struct {
	SupportedEndpointTypesByGroup map[string][]constant.EndpointType `json:"supported_endpoint_types_by_group,omitempty"`

	Icon                   string                       `json:"icon,omitempty"`
	ModelName              string                       `json:"model_name"`
	VendorID               int                          `json:"vendor_id"`
	QuotaType              int                          `json:"quota_type"`
	ModelRatio             float64                      `json:"model_ratio"`
	ModelPrice             float64                      `json:"model_price"`
	CompletionRatio        float64                      `json:"completion_ratio"`
	CacheRatio             *float64                     `json:"cache_ratio"`
	CreateCacheRatio       *float64                     `json:"create_cache_ratio"`
	ImageRatio             *float64                     `json:"image_ratio"`
	AudioRatio             *float64                     `json:"audio_ratio"`
	AudioCompletionRatio   *float64                     `json:"audio_completion_ratio"`
	EnableGroup            []string                     `json:"enable_groups"`
	SupportedEndpointTypes []constant.EndpointType      `json:"supported_endpoint_types"`
	BillingMode            string                       `json:"billing_mode"`
	BillingExpr            string                       `json:"billing_expr"`
	BillingVariantsPresent bool                         `json:"billing_variants_present"`
	OrdinaryPriceAvailable *bool                        `json:"ordinary_price_available,omitempty"`
	PricingVersion         string                       `json:"pricing_version"`
	ContextLength          *int                         `json:"context_length"`
	MaxOutputTokens        *int                         `json:"max_output_tokens"`
	KnowledgeCutoff        string                       `json:"knowledge_cutoff"`
	ReleaseDate            string                       `json:"release_date"`
	ParameterCount         string                       `json:"parameter_count"`
	InputModalities        []string                     `json:"input_modalities"`
	OutputModalities       []string                     `json:"output_modalities"`
	Capabilities           []string                     `json:"capabilities"`
	DisplayCategories      model.ModelDisplayCategories `json:"display_categories,omitempty"`
	BonusEligible          *bool                        `json:"bonus_eligible"`
}

type publicCatalog struct {
	TierStamp   string
	snapshot    model.PricingCatalogSnapshot
	Models      []publicCatalogModel
	GroupRatio  map[string]float64
	UsableGroup map[string]string
	AutoGroups  []string
}

func publicTierAliases() (map[string]string, map[string]float64) {
	usableGroup := setting.GetUserUsableGroupsCopy()
	ratios := ratio_setting.GetGroupRatioCopy()
	aliases := make(map[string]string)
	groupRatio := make(map[string]float64)
	for group := range usableGroup {
		if model.IsExclusiveGroup(group) {
			continue
		}
		ratio, ok := ratios[group]
		if !ok || math.IsNaN(ratio) || math.IsInf(ratio, 0) || ratio < 0 {
			continue
		}
		key := "rate-" + strconv.FormatFloat(ratio, 'f', -1, 64)
		aliases[group] = key
		groupRatio[key] = ratio
	}
	return aliases, groupRatio
}

func publicTierKeys(row model.Pricing, aliases map[string]string) []string {
	if row.ModelName == "stealth/pixel-canary" {
		return nil
	}
	var groups []string
	for _, group := range row.EnableGroup {
		if alias, ok := aliases[group]; ok && !slices.Contains(groups, alias) {
			groups = append(groups, alias)
		}
	}
	return groups
}

// One bounded cache entry, keyed by the immutable pricing rows and the
// effective alias map. Rows are replaced, not mutated, on catalogue rebuild.
// The comparison is internal; the stamp never hashes a real group name.
type publicTierStampCache struct {
	mu      sync.Mutex
	rows    []model.Pricing
	aliases map[string]string
	stamp   string
}

var currentPublicTierStamp publicTierStampCache

func (cache *publicTierStampCache) get(rows []model.Pricing, aliases map[string]string) string {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.stamp != "" && len(rows) == len(cache.rows) &&
		(len(rows) == 0 || &rows[0] == &cache.rows[0]) && maps.Equal(aliases, cache.aliases) {
		return cache.stamp
	}
	cache.rows, cache.aliases, cache.stamp = rows, maps.Clone(aliases), publicTierStamp(rows, aliases)
	return cache.stamp
}

// A compatibility key, not a policy revision: hash only model names, units
// and rate-* keys already in the anonymous catalogue. Group identities, private
// changes and the number of suppliers at a given rate are not observable.
func publicTierStamp(rows []model.Pricing, aliases map[string]string) string {
	projection := make([]string, 0, len(rows))
	for _, row := range rows {
		keys := publicTierKeys(row, aliases)
		if len(keys) == 0 {
			continue
		}
		slices.Sort(keys)
		units := []string{strconv.Itoa(row.QuotaType)}
		for _, price := range []float64{row.ModelRatio, row.ModelPrice, row.CompletionRatio} {
			units = append(units, strconv.FormatFloat(price, 'g', -1, 64))
		}
		for _, price := range []*float64{row.CacheRatio, row.CreateCacheRatio, row.ImageRatio, row.AudioRatio, row.AudioCompletionRatio} {
			literal := "-"
			if price != nil {
				literal = strconv.FormatFloat(*price, 'g', -1, 64)
			}
			units = append(units, literal)
		}
		ordinary := "-"
		if price := row.WithOrdinaryPriceScope(aliases).OrdinaryPriceAvailable; price != nil {
			ordinary = strconv.FormatBool(*price)
		}
		units = append(units, ordinary, strconv.FormatBool(len(row.BillingPluginVariants) > 0),
			strconv.Quote(row.BillingMode), strconv.Quote(row.BillingExpr))
		projection = append(projection, strconv.Quote(row.ModelName)+":"+strings.Join(units, ":")+":"+strings.Join(keys, ","))
	}
	slices.Sort(projection)
	digest := sha256.Sum256([]byte(strings.Join(projection, "\n")))
	return hex.EncodeToString(digest[:])
}

// buildPublicCatalog never consults caller identity. Both JSON pricing and AI
// documentation use the same public groups, display-only tiers and model fields.
func buildPublicCatalog() publicCatalog {
	aliases, groupRatio := publicTierAliases()
	publicGroups := make(map[string]string)
	for key := range groupRatio {
		publicGroups[key] = "价格档位 ×" + strings.TrimPrefix(key, "rate-")
	}
	autoGroups := make([]string, 0)
	for _, group := range setting.GetAutoGroups() {
		if group == "" || group == "auto" {
			continue
		}
		if alias, ok := aliases[group]; ok && !slices.Contains(autoGroups, alias) {
			autoGroups = append(autoGroups, alias)
		}
	}
	snapshot := model.GetPricingCatalogSnapshot()
	// Only published aliases are visible. An unpriced or invalid group must not
	// justify a base quote for a model published through some other group.
	rows := publicPricingRows(model.FilterPricingByUsableGroups(snapshot.Rows, aliases), aliases)
	return publicCatalog{TierStamp: currentPublicTierStamp.get(snapshot.Rows, aliases), snapshot: snapshot, Models: rows, GroupRatio: groupRatio, UsableGroup: publicGroups, AutoGroups: autoGroups}
}

// GetPublicPricing serves the anonymous marketing catalogue. It always projects
// the public usable-group set and never consults a caller identity, so a stray
// cookie, bearer token, or forged context value cannot reveal private groups or
// personalized discounts.
func readPublicCatalog(ctx context.Context) (publicCatalog, error) {
	guard, err := model.BeginGroupConfigRead(ctx)
	if err != nil {
		return publicCatalog{}, err
	}
	defer guard.Close()
	catalog := buildPublicCatalog()
	if err := guard.Finish(); err != nil {
		return publicCatalog{}, err
	}
	return catalog, nil
}

func GetPublicPricing(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	catalog, err := readPublicCatalog(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "Pricing is temporarily unavailable"})
		return
	}
	publicVendorIDs := make(map[int]bool)
	publicEndpoints := make(map[string][]constant.EndpointType, len(catalog.Models))
	for _, row := range catalog.Models {
		publicVendorIDs[row.VendorID] = true
		publicEndpoints[row.ModelName] = row.SupportedEndpointTypes
	}
	endpointMap := catalog.snapshot.ProjectEndpointPaths(publicEndpoints)
	vendors := make([]gin.H, 0)
	for _, vendor := range catalog.snapshot.Vendors {
		if !publicVendorIDs[vendor.ID] {
			continue
		}
		vendors = append(vendors, gin.H{"id": vendor.ID, "name": vendor.Name, "icon": model.PublicCatalogIconID(vendor.Icon)})
	}

	c.JSON(http.StatusOK, gin.H{
		"success":                     true,
		"data":                        catalog.Models,
		"vendors":                     vendors,
		"group_ratio":                 catalog.GroupRatio,
		"usable_group":                catalog.UsableGroup,
		"supported_endpoint":          endpointMap,
		"auto_groups":                 catalog.AutoGroups,
		"pricing_version":             pricingVersion,
		"public_tier_stamp":           catalog.TierStamp,
		"group_keys_are_display_only": true,
	})
}

// Anonymous catalog fields are an allowlist. Routing identities, operator notes,
// plugin identities and future host fields must not automatically become public.
func publicPricingRows(rows []model.Pricing, aliases map[string]string) []publicCatalogModel {
	result := make([]publicCatalogModel, 0, len(rows))
	for _, row := range rows {
		groups := publicTierKeys(row, aliases)
		if len(groups) == 0 {
			continue
		}
		endpointTypes, endpointTypesByGroup := row.ProjectEndpointGroups(aliases)
		result = append(result, publicCatalogModel{
			ModelName: row.ModelName, VendorID: row.VendorID, Icon: model.PublicCatalogIconID(row.Icon),
			QuotaType: row.QuotaType, ModelRatio: row.ModelRatio,
			ModelPrice: row.ModelPrice, CompletionRatio: row.CompletionRatio,
			CacheRatio: row.CacheRatio, CreateCacheRatio: row.CreateCacheRatio,
			ImageRatio: row.ImageRatio, AudioRatio: row.AudioRatio,
			AudioCompletionRatio: row.AudioCompletionRatio,
			EnableGroup:          groups, SupportedEndpointTypes: endpointTypes,
			SupportedEndpointTypesByGroup: endpointTypesByGroup,
			BillingMode:                   row.BillingMode, BillingExpr: row.BillingExpr,
			BillingVariantsPresent: len(row.BillingPluginVariants) > 0,
			OrdinaryPriceAvailable: row.OrdinaryPriceAvailable,
			PricingVersion:         row.PricingVersion,
			ContextLength:          row.ContextLength, MaxOutputTokens: row.MaxOutputTokens,
			KnowledgeCutoff: row.KnowledgeCutoff, ReleaseDate: row.ReleaseDate,
			ParameterCount: row.ParameterCount, InputModalities: row.InputModalities,
			OutputModalities: row.OutputModalities, Capabilities: row.Capabilities,
			BonusEligible:     row.BonusEligible,
			DisplayCategories: row.DisplayCategories,
		})
	}
	return result
}
