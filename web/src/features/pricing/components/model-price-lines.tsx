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
import { useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { DEFAULT_TOKEN_UNIT } from '../constants'
import { useBillingTime } from '../hooks/use-billing-time'
import {
  getCardExamplePrice,
  getDynamicDisplayGroupRatio,
  getDynamicPriceUnitLabelKey,
  getDynamicPricingSummary,
  isUnconfiguredTaskUsageModel,
} from '../lib/dynamic-price'
import { activeBillingExpressions } from '../lib/market-groups'
import { isTokenBasedModel } from '../lib/model-helpers'
import {
  hasRedactedProviderPricing,
  isCatalogPriceUnavailable,
  withBasePricing,
} from '../lib/plugin-pricing'
import { formatPrice, formatRequestPrice } from '../lib/price'
import { taskPriceLabel, taskUsageUnitLabel } from '../lib/task-price-display'
import type { PriceType, PricingModel, TokenUnit } from '../types'

export interface ModelPriceOptions {
  priceRate?: number
  usdExchangeRate?: number
  tokenUnit?: TokenUnit
  showRechargePrice?: boolean
  selectedGroup?: string
}

type DynamicSummary = NonNullable<ReturnType<typeof getDynamicPricingSummary>>

function PriceItem(props: {
  label?: ReactNode
  price: string
  unit: string
  /** Cache prices step back behind input and output. */
  secondary?: boolean
}) {
  return (
    <span className='inline-flex max-w-full min-w-0 flex-wrap items-baseline gap-x-1'>
      {props.label && (
        <span className='text-muted-foreground min-w-0 [overflow-wrap:anywhere]'>
          {props.label}
        </span>
      )}
      <span
        className={cn(
          'min-w-0 font-mono [overflow-wrap:anywhere] tabular-nums',
          props.secondary ? 'text-muted-foreground' : 'font-semibold'
        )}
      >
        {props.price}
        <span className='text-muted-foreground font-sans font-normal'>
          /{props.unit}
        </span>
      </span>
    </span>
  )
}

function PriceNote(props: { children: ReactNode }) {
  return (
    <span className='text-muted-foreground basis-full [overflow-wrap:anywhere]'>
      {props.children}
    </span>
  )
}

function DynamicPrices(props: {
  summary: DynamicSummary
  tokenUnitLabel: string
  example: ReturnType<typeof getCardExamplePrice>
}) {
  const { t, i18n } = useTranslation()
  const { summary, example } = props
  if (summary.isSpecialExpression) {
    return (
      <div className='min-w-0 basis-full'>
        <span className='text-warning'>{t('Special billing expression')}</span>
        <code className='text-muted-foreground mt-1 line-clamp-2 block font-mono text-xs break-all'>
          {summary.rawExpression}
        </code>
      </div>
    )
  }
  const entries = [
    ...summary.primaryEntries.slice(0, summary.providerCount ? 2 : undefined),
    ...summary.secondaryEntries.filter(
      (entry) => entry.field === 'cacheReadPrice' && entry.unit === 'token'
    ),
  ]
  if (entries.length === 0) {
    return (
      <PriceNote>
        {summary.hasUnconfiguredProviders
          ? t('Usage-based billing · price not configured')
          : t('Dynamic Pricing')}
      </PriceNote>
    )
  }
  const showTier =
    summary.isTaskUsage &&
    summary.tierCount > 1 &&
    Boolean(summary.tier?.label) &&
    !summary.primaryEntries.some((entry) => entry.formattedRange)
  return (
    <>
      {entries.map((entry) => {
        const unitLabelKey = getDynamicPriceUnitLabelKey(entry)
        const cached = entry.field === 'cacheReadPrice'
        let label = t(cached ? 'Cached' : entry.shortLabel)
        if (entry.labelKind === 'schema') {
          label = taskPriceLabel(
            entry.description,
            entry.shortLabel,
            i18n.language
          )
        }
        return (
          <PriceItem
            key={entry.key}
            label={label}
            price={entry.formattedRange ?? entry.formatted}
            secondary={cached}
            unit={taskUsageUnitLabel(
              entry,
              i18n.language,
              unitLabelKey ? t(unitLabelKey) : props.tokenUnitLabel
            )}
          />
        )
      })}
      {summary.from && <PriceNote>{t('Starting price')}</PriceNote>}
      {summary.isTimePricing && (
        <PriceNote>{t('Current period price')}</PriceNote>
      )}
      {summary.isMixedBilling && (
        <PriceNote>{t('Token or per-call pricing')}</PriceNote>
      )}
      {example && (
        <PriceNote>
          {example.label} ≈ {example.formatted}
        </PriceNote>
      )}
      {showTier && <PriceNote>({summary.tier?.label})</PriceNote>}
    </>
  )
}

/** Every price a card quotes, on one wrapping line. */
export function ModelPriceLines(props: {
  /** The quoted copy of the model, scoped to the groups on screen. */
  model: PricingModel
  options: ModelPriceOptions
}) {
  const { t } = useTranslation()
  const {
    tokenUnit = DEFAULT_TOKEN_UNIT,
    priceRate = 1,
    usdExchangeRate = 1,
    showRechargePrice = false,
    selectedGroup,
  } = props.options
  // Prices summarise the model-level price when ordinary requests pay it.
  const model = useMemo(
    () => withBasePricing(props.model, selectedGroup),
    [props.model, selectedGroup]
  )
  const expressions = useMemo(() => activeBillingExpressions([model]), [model])
  const billingTime = useBillingTime(expressions)
  const currency = useSystemConfigStore((state) => state.config.currency)
  const dynamicOptions = useMemo(
    () => ({
      now: billingTime === undefined ? undefined : new Date(billingTime),
      tokenUnit,
      showRechargePrice,
      priceRate,
      usdExchangeRate,
      groupRatioMultiplier: getDynamicDisplayGroupRatio(model, selectedGroup),
    }),
    [
      model,
      selectedGroup,
      billingTime,
      tokenUnit,
      showRechargePrice,
      priceRate,
      usdExchangeRate,
    ]
  )
  const summary = useMemo(
    () => getDynamicPricingSummary(model, dynamicOptions),
    // Currency is read indirectly by the price formatter.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [model, dynamicOptions, currency]
  )
  const example = useMemo(
    () => getCardExamplePrice(model, dynamicOptions),
    // Currency is read indirectly by the price formatter.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [model, dynamicOptions, currency]
  )
  const tokenUnitLabel = tokenUnit === 'K' ? '1K' : '1M'
  const redacted = hasRedactedProviderPricing(model)
  const unavailable = isCatalogPriceUnavailable(model)

  let prices: ReactNode
  if (unavailable) {
    prices = (
      <PriceNote>
        {redacted ? t('Sign in to view provider pricing') : t('Unset price')}
      </PriceNote>
    )
  } else if (summary) {
    prices = (
      <DynamicPrices
        summary={summary}
        tokenUnitLabel={tokenUnitLabel}
        example={example}
      />
    )
  } else if (isUnconfiguredTaskUsageModel(model)) {
    prices = (
      <PriceNote>{t('Usage-based billing · price not configured')}</PriceNote>
    )
  } else if (isTokenBasedModel(model)) {
    const types: { type: PriceType; label: string }[] = [
      { type: 'input', label: t('Input') },
      { type: 'output', label: t('Output') },
    ]
    if (model.cache_ratio != null) {
      types.push({ type: 'cache', label: t('Cached') })
    }
    prices = types.map(({ type, label }) => (
      <PriceItem
        key={type}
        label={label}
        secondary={type === 'cache'}
        price={formatPrice(
          model,
          type,
          tokenUnit,
          showRechargePrice,
          priceRate,
          usdExchangeRate,
          selectedGroup
        )}
        unit={tokenUnitLabel}
      />
    ))
  } else {
    prices = (
      <PriceItem
        price={formatRequestPrice(
          model,
          showRechargePrice,
          priceRate,
          usdExchangeRate,
          selectedGroup
        )}
        unit={t('request')}
      />
    )
  }

  return (
    <div
      role='group'
      aria-label={t('Pricing')}
      className='flex min-w-0 flex-wrap items-baseline gap-x-3 gap-y-1 text-sm'
    >
      {prices}
      {summary?.providerCount && (
        <PriceNote>
          {t('{{count}} providers', { count: summary.providerCount })}
          {summary.hasUnconfiguredProviders &&
            ` · ${t('Not configured for some providers')}`}
        </PriceNote>
      )}
      {redacted && !unavailable && (
        <PriceNote>{t('Sign in to view provider pricing')}</PriceNote>
      )}
    </div>
  )
}
