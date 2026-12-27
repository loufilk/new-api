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
import { ChevronDown, RotateCcw } from 'lucide-react'
import { memo, useId, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'

import { FILTER_ALL } from '../constants'
import {
  useFilterOptions,
  type FilterOptionsInput,
} from '../hooks/use-filter-options'
import type { MarketActivityByGroup } from '../types'
import { FilterChips } from './filter-chips'
import { GroupRateList } from './group-rate-list'

function FoldedFilter(props: {
  title: string
  open: boolean
  children: ReactNode
}) {
  return (
    <Collapsible defaultOpen={props.open} className='border-t pt-3'>
      <CollapsibleTrigger className='focus-visible:ring-ring/50 group flex min-h-8 w-full items-center justify-between rounded-md text-sm font-semibold outline-none focus-visible:ring-2'>
        {props.title}
        <ChevronDown
          aria-hidden
          className='text-muted-foreground size-4 transition-transform duration-200 group-aria-expanded:rotate-180'
        />
      </CollapsibleTrigger>
      <CollapsibleContent className='pt-2'>{props.children}</CollapsibleContent>
    </Collapsible>
  )
}

export interface PricingSidebarProps extends FilterOptionsInput {
  groupMarketActivity?: MarketActivityByGroup
  groupRatios?: Record<string, number>
  hasActiveFilters?: boolean
  onClearFilters?: () => void
  onPlatformChange: (value: string) => void
  onQuotaTypeChange: (value: string) => void
  onEndpointTypeChange: (value: string) => void
  onGroupChange: (value: string) => void
}

export const PricingSidebar = memo(function PricingSidebar(
  props: PricingSidebarProps
) {
  const { t } = useTranslation()
  const id = useId()
  const options = useFilterOptions(props)
  // Anonymous visitors choose a price tier unless named lines are published.
  const tiersOnly =
    Boolean(props.displayTiers) &&
    !options.groups.some((group) => props.groupCatalog?.[group]?.public_line)
  return (
    <section aria-label={t('Filter')} className='min-w-0 space-y-4'>
      <div>
        <div className='flex min-h-7 items-center justify-between gap-2'>
          <h2 className='text-sm font-semibold'>{t('Filter')}</h2>
          {props.onClearFilters && (
            <Button
              type='button'
              variant='ghost'
              size='sm'
              className='-me-2'
              disabled={!props.hasActiveFilters}
              aria-label={t('Reset filters')}
              onClick={props.onClearFilters}
            >
              <RotateCcw aria-hidden />
              {t('Reset')}
            </Button>
          )}
        </div>
        <p className='text-muted-foreground text-xs leading-5'>
          {tiersOnly
            ? t('Pick a price tier to see its models and prices.')
            : t('Pick a group to see its models and prices.')}
        </p>
      </div>
      <div className='space-y-2'>
        <div className='flex flex-wrap items-baseline justify-between gap-x-2'>
          <h3 className='text-sm font-semibold'>{t('Platform')}</h3>
          <span id={`${id}-platform`} className='text-muted-foreground text-xs'>
            {props.displayTiers ? t('Models') : t('Available group counts')}
          </span>
        </div>
        <FilterChips
          title={t('Platform')}
          descriptionId={`${id}-platform`}
          value={props.platform}
          options={options.platforms}
          onChange={props.onPlatformChange}
        />
      </div>
      <div className='space-y-2'>
        <h3 className='text-sm font-semibold'>
          {tiersOnly ? t('Pricing tiers') : t('Group')}
        </h3>
        <GroupRateList
          title={tiersOnly ? t('Pricing tiers') : t('Group')}
          groups={options.groups}
          catalog={props.groupCatalog}
          activity={props.groupMarketActivity}
          ratios={props.groupRatios}
          displayTiers={props.displayTiers}
          value={props.groupFilter}
          onChange={props.onGroupChange}
        />
      </div>
      <FoldedFilter
        title={t('Pricing Type')}
        open={props.quotaTypeFilter !== FILTER_ALL}
      >
        <FilterChips
          title={t('Pricing Type')}
          value={props.quotaTypeFilter}
          options={options.quotas}
          onChange={props.onQuotaTypeChange}
        />
      </FoldedFilter>
      <FoldedFilter
        title={t('Endpoint Type')}
        open={props.endpointTypeFilter !== FILTER_ALL}
      >
        <FilterChips
          title={t('Endpoint Type')}
          value={props.endpointTypeFilter}
          options={options.endpoints}
          onChange={props.onEndpointTypeChange}
        />
      </FoldedFilter>
    </section>
  )
})
