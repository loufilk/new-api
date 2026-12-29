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
import { ChevronRight } from 'lucide-react'
import { memo, useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { CatalogModelIcon } from '@/components/catalog-model-icon'
import { CopyButton } from '@/components/copy-button'
import { Button } from '@/components/ui/button'

import { FILTER_ALL } from '../constants'
import { parseTags } from '../lib/filters'
import {
  catalogModelPlatformIcon,
  getMarketPriceModel,
  marketGroupLabel,
} from '../lib/market-groups'
import { marketMeasurements } from '../lib/market-measurements'
import { quotedMarketGroups } from '../lib/market-result-groups'
import {
  getModelEndpoints,
  getModelEndpointTypes,
  type ModelEndpointMap,
} from '../lib/model-endpoints'
import { modelFacts } from '../lib/model-facts'
import { scopeProviderPricing } from '../lib/plugin-pricing'
import type { PricingModel } from '../types'
import { MarketGroupIcon } from './market-group-icon'
import { ModelBillingModeBadge } from './model-billing-mode-badge'
import { ModelPageLink } from './model-page-link'
import type { ModelPerfBadgeData } from './model-perf-badge'
import { ModelPriceLines, type ModelPriceOptions } from './model-price-lines'
import { SuccessSamples } from './success-samples'

const MAX_LABELS = 3

export interface ModelCardProps extends ModelPriceOptions {
  model: PricingModel
  onClick: (modelName: string) => void
  platformPriceGroups?: ReadonlySet<string>
  perf?: ModelPerfBadgeData
  endpointMap?: ModelEndpointMap
}

export const ModelCard = memo(function ModelCard(props: ModelCardProps) {
  const { t } = useTranslation()
  const { model, selectedGroup } = props
  const quote = useMemo(
    () =>
      scopeProviderPricing(
        getMarketPriceModel(model, props.platformPriceGroups),
        selectedGroup
      ),
    [model, props.platformPriceGroups, selectedGroup]
  )
  const groupKeys = quotedMarketGroups(quote, selectedGroup)
  const groups = groupKeys.map((group) =>
    marketGroupLabel(group, model.group_catalog)
  )
  const lowestOfMany =
    groups.length > 1 && (!selectedGroup || selectedGroup === FILTER_ALL)
  const endpoints = props.endpointMap
    ? getModelEndpoints(model, props.endpointMap, selectedGroup).map(
        (endpoint) => endpoint.type
      )
    : getModelEndpointTypes(model, selectedGroup)
  const labels = [...new Set([...endpoints, ...parseTags(model.tags)])]
  const { success } = marketMeasurements(props.perf)
  const description = model.description || modelFacts(model, t)

  return (
    <article className='bg-card hover:border-foreground/25 flex h-full min-w-0 flex-col gap-3 rounded-xl border p-4 transition-colors'>
      <div className='flex min-w-0 items-start gap-3'>
        <span
          aria-hidden
          className='bg-muted/60 flex size-10 shrink-0 items-center justify-center rounded-lg'
        >
          <CatalogModelIcon
            icon={model.icon}
            vendorIcon={model.vendor_icon}
            vendorName={model.vendor_name}
            platformIcon={catalogModelPlatformIcon(model)}
            name={model.model_name}
            size={26}
          />
        </span>
        <h3
          className='min-h-10 min-w-0 flex-1 content-center font-mono text-sm leading-snug font-semibold [overflow-wrap:anywhere]'
          title={model.model_name}
        >
          <ModelPageLink
            name={model.model_name}
            onOpen={props.onClick}
            className='hover:underline'
          >
            {model.model_name}
          </ModelPageLink>
        </h3>
        <div className='flex shrink-0 items-center gap-1 pt-1.5'>
          <Button
            type='button'
            variant='outline'
            size='sm'
            className='pe-1'
            onClick={() => props.onClick(model.model_name || '')}
          >
            {t('Details')}
            <ChevronRight aria-hidden className='text-muted-foreground' />
          </Button>
          <CopyButton
            value={model.model_name}
            tooltip={t('Copy model name')}
            variant='outline'
            className='size-7 rounded-md'
            iconClassName='size-3.5'
          />
        </div>
      </div>
      <ModelPriceLines model={quote} options={props} />
      {description && (
        <p className='text-muted-foreground line-clamp-3 text-sm leading-6 break-words'>
          {description}
        </p>
      )}
      <div className='text-muted-foreground mt-auto space-y-1.5 pt-1 text-xs'>
        <div className='flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1'>
          {groups.length > 0 && (
            <span
              role='group'
              aria-label={t('Groups')}
              title={groups.join(', ')}
              className='flex max-w-full min-w-0 items-center gap-1'
            >
              {lowestOfMany && (
                <span className='shrink-0'>{t('Lowest price')}</span>
              )}
              <MarketGroupIcon
                meta={model.group_catalog?.[groupKeys[0]]}
                size={13}
              />
              <span className='text-foreground truncate'>{groups[0]}</span>
              {groups.length > 1 && (
                <span className='shrink-0'>+{groups.length - 1}</span>
              )}
            </span>
          )}
          <ModelBillingModeBadge
            model={quote}
            appearance='caption'
            className='text-muted-foreground'
          />
        </div>
        <div className='flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1'>
          {labels.length > 0 && (
            <div
              role='group'
              aria-label={t('Tags')}
              title={labels.join(', ')}
              className='flex min-w-0 flex-wrap gap-x-3 gap-y-1'
            >
              {labels.slice(0, MAX_LABELS).map((label) => (
                <span key={label} className='[overflow-wrap:anywhere]'>
                  {label}
                </span>
              ))}
              {labels.length > MAX_LABELS && (
                <span>+{labels.length - MAX_LABELS}</span>
              )}
            </div>
          )}
          {success && (
            <span
              role='group'
              aria-label={t('24h success rate')}
              title={t('24h success rate')}
              className='ms-auto flex items-center gap-1.5 tabular-nums'
            >
              <SuccessSamples perf={props.perf} />
              {success}
            </span>
          )}
        </div>
      </div>
    </article>
  )
})
