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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import type { FilterChip } from '../components/filter-chips'
import { MarketGroupIcon } from '../components/market-group-icon'
import {
  FILTER_ALL,
  getEndpointTypeLabels,
  getQuotaTypeLabels,
} from '../constants'
import { getModelQuotaType } from '../lib/filters'
import { marketFacets } from '../lib/market-facets'
import { marketGroupLabel } from '../lib/market-groups'
import { getModelEndpointTypes } from '../lib/model-endpoints'
import type { MarketGroupCatalog, PricingModel } from '../types'

export interface FilterOptionsInput {
  facets?: ReturnType<typeof marketFacets>
  displayTiers?: boolean
  platform: string
  quotaTypeFilter: string
  endpointTypeFilter: string
  groupFilter: string
  groups: string[]
  groupCatalog?: MarketGroupCatalog
  models: PricingModel[]
}

/** Choices of every market filter, counted within the current platform and group. */
export function useFilterOptions(props: FilterOptionsInput) {
  const { t } = useTranslation()
  const { models, groups, groupCatalog, platform, groupFilter } = props
  const displayTiers = props.displayTiers ?? false
  const facets = useMemo(
    () =>
      props.facets ??
      marketFacets(models, groups, groupCatalog, platform, displayTiers),
    [props.facets, models, groups, groupCatalog, platform, displayTiers]
  )
  const counts = useMemo(() => {
    const endpoints = new Map<string, number>()
    const quotas = { token: 0, request: 0, task: 0 }
    const groupModels =
      groupFilter === FILTER_ALL
        ? facets.visibleModels
        : facets.visibleModels.filter((model) =>
            model.enable_groups.includes(groupFilter)
          )
    for (const model of groupModels) {
      for (const type of new Set(getModelEndpointTypes(model, groupFilter))) {
        endpoints.set(type, (endpoints.get(type) ?? 0) + 1)
      }
      const quota = getModelQuotaType(model, groupFilter)
      if (quota) quotas[quota]++
    }
    return { endpoints, quotas, total: groupModels.length }
  }, [facets.visibleModels, groupFilter])

  const all = (count: number): FilterChip => ({
    value: FILTER_ALL,
    label: t('All'),
    count,
  })
  const quotaLabels = getQuotaTypeLabels(t)
  const endpointLabels: Record<string, string> = getEndpointTypeLabels(t)
  const endpointKeys = new Set([
    ...Object.keys(endpointLabels),
    ...counts.endpoints.keys(),
  ])
  endpointKeys.delete(FILTER_ALL)

  return {
    groups: [...facets.visibleGroups].sort(
      (a, b) =>
        (groupCatalog?.[a]?.sort_order ?? 0) -
          (groupCatalog?.[b]?.sort_order ?? 0) ||
        marketGroupLabel(a, groupCatalog).localeCompare(
          marketGroupLabel(b, groupCatalog)
        )
    ),
    platforms: [
      all(displayTiers ? models.length : groups.length),
      ...facets.options.map((option): FilterChip => ({
        value: option.key,
        label: option.key === 'other' ? t('Other') : option.label,
        leading: <MarketGroupIcon brandIcon={option.icon} />,
        count: option.count,
      })),
    ],
    quotas: [
      all(counts.total),
      ...Object.entries(counts.quotas)
        .filter(([key, count]) => count > 0 || key === props.quotaTypeFilter)
        .map(([key, count]): FilterChip => ({
          value: key,
          label: quotaLabels[key as keyof typeof counts.quotas],
          count,
        })),
    ],
    endpoints: [
      all(counts.total),
      ...[...endpointKeys]
        .map((key): FilterChip => ({
          value: key,
          label: endpointLabels[key] ?? key,
          count: counts.endpoints.get(key) ?? 0,
        }))
        .filter(
          (option) =>
            Boolean(option.count) || option.value === props.endpointTypeFilter
        ),
    ],
  }
}
