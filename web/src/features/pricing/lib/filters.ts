/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import {
  SORT_OPTIONS,
  MODEL_ORDER_SORTS,
  normalizeSortOption,
  FILTER_ALL,
  QUOTA_TYPES,
  QUOTA_TYPE_VALUES,
  ENDPOINT_TYPES,
  type QuotaTypeOption,
  type SortOption,
} from '../constants'
import type { ModelOrder, PricingModel } from '../types'
import { compileBillingExpression } from './billing-expression/parser'
import { visitExpression } from './billing-expression/types'
import { callPrice } from './display-price'
import {
  getCardExamplePrice,
  getDynamicPricingSummary,
  hasTaskUsageSchema,
  isUnconfiguredTaskUsageModel,
} from './dynamic-price'
import { getMarketPriceModel } from './market-groups'
import { getModelEndpointTypes } from './model-endpoints'
import { getDisplayGroupRatio, isTokenBasedModel } from './model-helpers'
import {
  hasRedactedProviderPricing,
  isCatalogPriceUnavailable,
  withBasePricing,
} from './plugin-pricing'
import { calculateTokenPrice } from './price'

// ----------------------------------------------------------------------------
// Filter Utilities
// ----------------------------------------------------------------------------

/**
 * Filter models by search query
 */
export function filterBySearch(
  models: PricingModel[],
  query: string,
  group?: string
): PricingModel[] {
  if (!query) return models

  const lowerQuery = query.trim().toLowerCase()
  return models.filter(
    (m) =>
      m.model_name?.toLowerCase().includes(lowerQuery) ||
      m.description?.toLowerCase().includes(lowerQuery) ||
      m.tags?.toLowerCase().includes(lowerQuery) ||
      m.vendor_name?.toLowerCase().includes(lowerQuery) ||
      getModelEndpointTypes(m, group).some((type) =>
        type.toLowerCase().includes(lowerQuery)
      ) ||
      m.enable_groups?.some(
        (group) =>
          group.toLowerCase().includes(lowerQuery) ||
          m.group_catalog?.[group]?.label?.toLowerCase().includes(lowerQuery)
      )
  )
}

/**
 * Filter models by vendor
 */
export function filterByVendor(
  models: PricingModel[],
  vendor: string
): PricingModel[] {
  if (vendor === FILTER_ALL) return models
  return models.filter((m) => m.vendor_name === vendor)
}

/**
 * Filter models by group
 */
export function filterByGroup(
  models: PricingModel[],
  group: string
): PricingModel[] {
  if (group === FILTER_ALL) return models
  return models.filter((m) => m.enable_groups?.includes(group))
}

/** Pricing category of the active configuration, shared by filters and counts. */
export function getModelQuotaType(
  listedModel: PricingModel,
  selectedGroup?: string
): Exclude<QuotaTypeOption, 'all'> | undefined {
  const model = withBasePricing(listedModel, selectedGroup)
  if (hasRedactedProviderPricing(model) && isCatalogPriceUnavailable(model)) {
    return undefined
  }
  // Task-usage models retain their own category.
  if (hasTaskUsageSchema(model)) return QUOTA_TYPES.TASK

  if (model.billing_mode === 'tiered_expr' && model.billing_expr) {
    const compiled = compileBillingExpression(model.billing_expr)
    if (compiled.status === 'ready') {
      if (!compiled.functions.has('fixed')) return QUOTA_TYPES.TOKEN

      // Only models whose pricing leaves are all fixed count as per-request.
      let hasTokenPricing = false
      visitExpression(compiled.ast, (node) => {
        if (node.kind !== 'call' || node.name !== 'tier') return
        const price = node.args[1]
        if (price.kind !== 'call' || price.name !== 'fixed') {
          hasTokenPricing = true
        }
      })
      return hasTokenPricing ? QUOTA_TYPES.TOKEN : QUOTA_TYPES.REQUEST
    }
  }

  // Preserve legacy classification when the expression cannot be parsed.
  if (model.quota_type === QUOTA_TYPE_VALUES.TOKEN) return QUOTA_TYPES.TOKEN
  if (model.quota_type === QUOTA_TYPE_VALUES.REQUEST) {
    return QUOTA_TYPES.REQUEST
  }
  return undefined
}

/**
 * Filter models by quota type
 */
export function filterByQuotaType(
  models: PricingModel[],
  quotaType: string,
  selectedGroup?: string
): PricingModel[] {
  if (quotaType === QUOTA_TYPES.ALL) return models
  return models.filter(
    (model) => getModelQuotaType(model, selectedGroup) === quotaType
  )
}

/**
 * Filter models by endpoint type
 */
export function filterByEndpointType(
  models: PricingModel[],
  endpointType: string,
  group?: string
): PricingModel[] {
  if (endpointType === ENDPOINT_TYPES.ALL) return models
  return models.filter((m) =>
    getModelEndpointTypes(m, group).includes(endpointType)
  )
}

type SortPriceKind = 'input' | 'output' | 'request'

const PRICE_SORTS: Partial<
  Record<SortOption, { kind: SortPriceKind; dir: 1 | -1 }>
> = {
  [SORT_OPTIONS.INPUT_PRICE_LOW]: { kind: 'input', dir: 1 },
  [SORT_OPTIONS.INPUT_PRICE_HIGH]: { kind: 'input', dir: -1 },
  [SORT_OPTIONS.OUTPUT_PRICE_LOW]: { kind: 'output', dir: 1 },
  [SORT_OPTIONS.OUTPUT_PRICE_HIGH]: { kind: 'output', dir: -1 },
  [SORT_OPTIONS.REQUEST_PRICE_LOW]: { kind: 'request', dir: 1 },
  [SORT_OPTIONS.REQUEST_PRICE_HIGH]: { kind: 'request', dir: -1 },
}

/**
 * Base USD price shown on the model card: input/output per 1M tokens, request
 * per call (task models use their first usage example). Undefined when the
 * model has no price of that kind.
 */
function getSortPrice(
  model: PricingModel,
  kind: SortPriceKind,
  now?: Date
): number | undefined {
  if (isCatalogPriceUnavailable(model)) return undefined
  if (kind === 'request') {
    const example = getCardExamplePrice(model, { tokenUnit: 'M', now })
    if (example) return example.total
  }
  const summary = getDynamicPricingSummary(model, { tokenUnit: 'M', now })
  if (kind === 'request') {
    if (summary) {
      return summary.entries.find(
        (entry) => entry.field === 'fixedPrice' || entry.field === 'modelPrice'
      )?.value
    }
    return isTokenBasedModel(model) ? undefined : callPrice(model)
  }
  if (summary) {
    const field = kind === 'input' ? 'inputPrice' : 'outputPrice'
    return summary.entries.find(
      (entry) => entry.field === field && entry.unit === 'token'
    )?.value
  }
  if (!isTokenBasedModel(model) || isUnconfiguredTaskUsageModel(model)) {
    return undefined
  }
  if (
    !isValidSortPrice(model.model_ratio) ||
    (kind === 'output' && !isValidSortPrice(model.completion_ratio))
  ) {
    return undefined
  }
  return calculateTokenPrice(model, kind, 1)
}

function isValidSortPrice(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0
}

function compareModelNames(a: PricingModel, b: PricingModel): number {
  return (a.model_name || '').localeCompare(b.model_name || '')
}

/** Compare admin usage rows using the same tie-breaking as the server. */
export function compareModelUsage(
  a: { name: string; usage: number },
  b: { name: string; usage: number }
): number {
  if (a.usage !== b.usage) return b.usage - a.usage
  if (a.usage === 0) return a.name.localeCompare(b.name)
  if (a.name === b.name) return 0
  return a.name < b.name ? -1 : 1
}

/**
 * Sort models by specified option
 */
export function sortModels(
  models: PricingModel[],
  sortBy: string,
  selectedGroup?: string,
  now?: Date,
  platformPriceGroups?: ReadonlySet<string>,
  modelOrder?: ModelOrder
): PricingModel[] {
  const sorted = [...models]

  const normalizedSort = normalizeSortOption(sortBy)
  const priceSort = PRICE_SORTS[normalizedSort]
  if (priceSort) {
    // Extracting the price parses the billing expression, so compute once
    const price = new Map(
      sorted.map((m) => {
        const quote = withBasePricing(
          getMarketPriceModel(m, platformPriceGroups),
          selectedGroup
        )
        const base = getSortPrice(quote, priceSort.kind, now)
        const value = isValidSortPrice(base)
          ? base * getDisplayGroupRatio(quote, selectedGroup)
          : undefined
        return [m, value] as const
      })
    )
    // Models without this kind of price stay last in both directions
    sorted.sort((a, b) => {
      const priceA = price.get(a)
      const priceB = price.get(b)
      if (priceA === undefined || priceB === undefined) {
        return Number(priceA === undefined) - Number(priceB === undefined)
      }
      return priceSort.dir * (priceA - priceB)
    })
    return sorted
  }

  if (MODEL_ORDER_SORTS.has(normalizedSort)) {
    const order = modelOrder?.[normalizedSort as keyof ModelOrder] ?? []
    const rank = new Map(order.map((name, index) => [name, index]))
    sorted.sort(
      (a, b) =>
        (rank.get(a.model_name) ?? order.length) -
          (rank.get(b.model_name) ?? order.length) || compareModelNames(a, b)
    )
    return sorted
  }

  return sorted.sort(compareModelNames)
}

/**
 * Apply all filters and sorting to models
 */
export function filterAndSortModels(
  models: PricingModel[],
  filters: {
    search: string
    vendor?: string
    group: string
    quotaType: string
    endpointType: string
    tag?: string
    sortBy: string
    modelOrder?: ModelOrder
    platformPriceGroups?: ReadonlySet<string>
    now?: Date
  }
): PricingModel[] {
  // A model offered through two matched groups is still one result. Membership
  // comes from the viewer-specific pricing response, never from its name/vendor.
  const platformGroups = filters.platformPriceGroups
  const platformModels = platformGroups
    ? models.filter((model) =>
        model.enable_groups?.some((group) => platformGroups.has(group))
      )
    : models
  let result = filterBySearch(platformModels, filters.search, filters.group)
  if (filters.vendor) result = filterByVendor(result, filters.vendor)
  result = filterByGroup(result, filters.group)
  result = filterByQuotaType(result, filters.quotaType, filters.group)
  result = filterByEndpointType(result, filters.endpointType, filters.group)
  if (filters.tag) result = filterByTag(result, filters.tag)
  result = sortModels(
    result,
    filters.sortBy,
    filters.group,
    filters.now,
    platformGroups,
    filters.modelOrder
  )

  // A model nobody has priced yet is not something a visitor can compare.
  const unpriced = new Set(
    result.filter((m) =>
      isCatalogPriceUnavailable(
        withBasePricing(getMarketPriceModel(m, platformGroups), filters.group)
      )
    )
  )
  if (unpriced.size === 0) return result
  return [...result.filter((model) => !unpriced.has(model)), ...unpriced]
}

/**
 * Parse tags from comma-separated string
 */
export function parseTags(tagsString?: string): string[] {
  if (!tagsString) return []
  return tagsString
    .split(/[,;|\s]+/)
    .map((t) => t.trim())
    .filter(Boolean)
}

/**
 * Extract all unique tags from models
 */
export function extractAllTags(models: PricingModel[]): string[] {
  const tagSet = new Set<string>()

  models.forEach((model) => {
    if (model.tags) {
      const tags = parseTags(model.tags)
      tags.forEach((tag) => {
        tagSet.add(tag.toLowerCase())
      })
    }
  })

  return [...tagSet].sort((a, b) => a.localeCompare(b))
}

/**
 * Filter models by tag
 */
export function filterByTag(
  models: PricingModel[],
  tag: string
): PricingModel[] {
  if (tag === FILTER_ALL) return models

  const tagLower = tag.toLowerCase()
  return models.filter((m) => {
    if (!m.tags) return false
    const modelTags = parseTags(m.tags).map((t) => t.toLowerCase())
    return modelTags.includes(tagLower)
  })
}
