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
import { useId } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

import { FILTER_ALL } from '../constants'
import { groupCatalogBadgeLabels } from '../lib/group-catalog-badges'
import { getRecentGroupActivity } from '../lib/group-market-activity'
import { marketGroupLabel } from '../lib/market-groups'
import type { MarketActivityByGroup, MarketGroupCatalog } from '../types'
import { GroupCatalogBadges } from './group-catalog-badges'
import { GroupMarketBadges } from './group-market-activity'
import { GroupRate } from './group-rate'
import { MarketGroupIcon } from './market-group-icon'

const ROW =
  'h-auto min-h-8 w-full justify-start gap-2 rounded-md px-2 py-1.5 text-start text-sm font-normal'

export interface GroupRateListProps {
  title: string
  groups: string[]
  catalog?: MarketGroupCatalog
  activity?: MarketActivityByGroup
  ratios?: Record<string, number>
  displayTiers?: boolean
  value: string
  onChange: (value: string) => void
}

export function GroupRateList(props: GroupRateListProps) {
  const { t } = useTranslation()
  const id = useId()
  const allActive = props.value === FILTER_ALL
  return (
    <div role='group' aria-label={props.title} className='-mx-2 grid gap-px'>
      <Button
        type='button'
        variant='ghost'
        aria-pressed={allActive}
        className={cn(ROW, allActive && 'bg-muted font-medium')}
        onClick={() => props.onChange(FILTER_ALL)}
      >
        {t('All · lowest price')}
      </Button>
      {props.groups.map((group, index) => {
        const meta = props.catalog?.[group]
        const label = marketGroupLabel(group, props.catalog)
        const active = props.value === group
        // The label of an anonymous price tier already is its multiplier.
        const ratio =
          props.displayTiers && !meta?.public_line
            ? undefined
            : props.ratios?.[group]
        const activity = getRecentGroupActivity(
          props.activity?.[group],
          meta?.public_line
        )
        const activityId = `${id}-activity-${index}`
        return (
          <Button
            key={group}
            type='button'
            variant='ghost'
            aria-pressed={active}
            aria-describedby={activity ? activityId : undefined}
            aria-label={[
              ...(meta?.exclusive ? [t('Exclusive')] : []),
              ...groupCatalogBadgeLabels(meta?.badges).map((key) => t(key)),
              label,
              ...(ratio == null ? [] : [`×${ratio}`]),
            ].join(' ')}
            title={meta?.description || label}
            className={cn(ROW, active && 'bg-muted font-medium')}
            onClick={() => props.onChange(group)}
          >
            <MarketGroupIcon meta={meta} />
            <span className='flex min-w-0 flex-1 flex-wrap items-center gap-x-1.5 gap-y-1'>
              <span className='min-w-0 [overflow-wrap:anywhere] whitespace-normal'>
                {label}
              </span>
              {meta?.exclusive && (
                <span className='rounded bg-violet-700 px-1 text-xs text-white'>
                  {t('Exclusive')}
                </span>
              )}
              <GroupCatalogBadges values={meta?.badges} />
              {activity && (
                <GroupMarketBadges id={activityId} activity={activity} />
              )}
            </span>
            {ratio != null && <GroupRate ratio={ratio} />}
          </Button>
        )
      })}
    </div>
  )
}
