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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { cn } from '@/lib/utils'

import type { ParsedTier } from '../lib/billing-expr'
import { formatBillingCondition } from '../lib/billing-expression/condition-display'
import { getTierCachePricingMode } from '../lib/cache-pricing'
import {
  getDynamicPriceEntries,
  getDynamicPriceUnitLabelKey,
  getDynamicPricingTiers,
  type DynamicPriceEntry,
} from '../lib/dynamic-price'
import { getRecentGroupActivity } from '../lib/group-market-activity'
import { getConfiguredGroupRatio } from '../lib/model-helpers'
import type { PricingModel, TokenUnit } from '../types'
import { CatalogGroupBadge } from './catalog-group-badge'
import { GroupMarketBadges } from './group-market-activity'
import { MarketCreateKey } from './market-create-key'

export type GroupPriceTableProps = {
  model: PricingModel
  groups: string[]
  groupRatio: Record<string, number>
  priceRate: number
  usdExchangeRate: number
  tokenUnit: TokenUnit
  showRechargePrice: boolean
}

type Tier = ReturnType<typeof getDynamicPricingTiers>[number]

function TierPicker(props: {
  tiers: Tier[]
  value: number
  onChange: (index: number) => void
}) {
  const { t, i18n } = useTranslation()
  const active = props.tiers[props.value]
  const condition =
    active && !('unitPrices' in active) && active.conditionText
      ? (formatBillingCondition(active.conditionText, t, i18n.language) ??
        active.conditionText)
      : null
  return (
    <div className='mb-3 space-y-2'>
      <div
        role='group'
        aria-label={t('Tier')}
        className='flex flex-wrap gap-1.5'
      >
        {props.tiers.map((tier, index) => (
          <button
            // Tier labels are free text and may repeat; the order is fixed.
            // eslint-disable-next-line react/no-array-index-key
            key={index}
            type='button'
            aria-pressed={index === props.value}
            onClick={() => props.onChange(index)}
            className={cn(
              'focus-visible:ring-ring/50 h-8 rounded-full px-3.5 text-sm transition-colors outline-none focus-visible:ring-2',
              index === props.value
                ? 'bg-foreground text-background'
                : 'bg-foreground/[0.045] hover:bg-foreground/[0.08]'
            )}
          >
            {tier.label || t('Default')}
          </button>
        ))}
      </div>
      {condition && (
        <p className='text-muted-foreground text-sm'>
          {t('Applies when {{condition}}', { condition })}
        </p>
      )}
    </div>
  )
}

/** Every group's price for one model in a single table, one group per row. */
export function GroupPriceTable(props: GroupPriceTableProps) {
  const { t } = useTranslation()
  const [tierIndex, setTierIndex] = useState(0)
  const tiers = getDynamicPricingTiers(props.model)
  const tier = tiers[tierIndex] ?? tiers[0]
  if (!tier) return null

  const unit = props.tokenUnit === 'K' ? '1K' : '1M'
  const cachePricingMode = getTierCachePricingMode(
    tiers.filter((item): item is ParsedTier => !('unitPrices' in item)),
    props.model.model_name
  )
  const entriesAt = (ratio: number): DynamicPriceEntry[] =>
    getDynamicPriceEntries(tier, {
      modelName: props.model.model_name,
      tokenUnit: props.tokenUnit,
      showRechargePrice: props.showRechargePrice,
      priceRate: props.priceRate,
      usdExchangeRate: props.usdExchangeRate,
      groupRatioMultiplier: ratio,
      cachePricingMode,
    })
  const fields = entriesAt(1)
  const rows = props.groups
    .map((group) => {
      const ratio = getConfiguredGroupRatio(props.groupRatio, group)
      return {
        group,
        ratio,
        prices: new Map(
          entriesAt(ratio).map((entry) => [entry.field, entry.formatted])
        ),
      }
    })
    .sort((a, b) => a.ratio - b.ratio)
  type Row = (typeof rows)[number]
  const displayOnly = props.model.group_keys_are_display_only
  const catalog = props.model.group_catalog
  const headClass = 'text-muted-foreground h-10 text-xs font-medium'

  const columns: StaticDataTableColumn<Row>[] = [
    {
      id: 'group',
      header: displayOnly ? t('Tier') : t('Group'),
      className: headClass,
      cellClassName: 'py-3',
      cell: ({ group }) => (
        <span className='flex min-w-0 flex-wrap items-center gap-1.5'>
          <CatalogGroupBadge group={group} catalog={catalog} />
          <GroupMarketBadges
            activity={getRecentGroupActivity(
              props.model.group_market_activity?.[group],
              catalog?.[group]?.public_line
            )}
          />
        </span>
      ),
    },
    {
      id: 'ratio',
      header: t('Ratio'),
      className: `${headClass} text-right`,
      cellClassName: 'text-muted-foreground py-3 text-right tabular-nums',
      cell: ({ group, ratio }) =>
        !displayOnly || catalog?.[group]?.public_line ? `${ratio}x` : null,
    },
    ...fields.map((field) => {
      const unitKey = getDynamicPriceUnitLabelKey(field)
      return {
        id: field.field,
        header: unitKey
          ? `${t(field.shortLabel)} / ${t(unitKey)}`
          : t(field.shortLabel),
        className: `${headClass} text-right`,
        cellClassName: 'py-3 text-right font-medium tabular-nums',
        cell: ({ prices }: Row) => prices.get(field.field) ?? '–',
      }
    }),
    {
      id: 'action',
      header: <span className='sr-only'>{t('Create API Key')}</span>,
      className: headClass,
      cellClassName: 'py-3 text-right',
      cell: ({ group }) => (
        <MarketCreateKey model={props.model} selectedGroup={group} compact />
      ),
    },
  ]

  return (
    <div>
      {tiers.length > 1 && (
        <TierPicker
          tiers={tiers}
          value={tiers.indexOf(tier)}
          onChange={setTierIndex}
        />
      )}
      <StaticDataTable
        className='-mx-4 rounded-none border-0 sm:mx-0'
        tableClassName='text-sm'
        headerRowClassName='hover:bg-transparent'
        data={rows}
        getRowKey={({ group }) => group}
        columns={columns}
      />
      <p className='text-muted-foreground mt-3 text-xs'>
        {t('Prices shown per {{unit}} tokens', { unit })}
        {' · '}
        {t('At 1×: {{prices}}', {
          prices: fields
            .slice(0, 2)
            .map((field) => `${t(field.shortLabel)} ${field.formatted}`)
            .join(' · '),
        })}
      </p>
    </div>
  )
}
