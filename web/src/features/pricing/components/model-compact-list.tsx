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
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CatalogModelIcon } from '@/components/catalog-model-icon'
import { Button } from '@/components/ui/button'

import { DEFAULT_PRICING_PAGE_SIZE } from '../constants'
import {
  catalogModelPlatformIcon,
  getMarketPriceModel,
} from '../lib/market-groups'
import type { PricingModel } from '../types'
import { ModelPriceCell, type ModelPriceCellOptions } from './model-price-cell'

/** The phone view of the catalog: one row per model, more rows on scroll. */
export function ModelCompactList(props: {
  models: PricingModel[]
  options: ModelPriceCellOptions
  platformPriceGroups?: ReadonlySet<string>
  onModelClick: (modelName: string) => void
}) {
  const { t } = useTranslation()
  const [limit, setLimit] = useState(DEFAULT_PRICING_PAGE_SIZE)
  const moreRef = useRef<HTMLDivElement>(null)
  const hasMore = limit < props.models.length

  useEffect(() => {
    const target = moreRef.current
    if (!target || !hasMore || typeof IntersectionObserver === 'undefined') {
      return
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setLimit((current) => current + DEFAULT_PRICING_PAGE_SIZE)
        }
      },
      { rootMargin: '320px' }
    )
    observer.observe(target)
    return () => observer.disconnect()
  }, [hasMore, limit])

  return (
    <div className='space-y-4'>
      <ul className='bg-card shadow-surface divide-border/70 divide-y overflow-hidden rounded-2xl'>
        {props.models.slice(0, limit).map((model) => (
          <li key={model.model_name}>
            <button
              type='button'
              className='active:bg-muted focus-visible:ring-ring/50 flex w-full items-center gap-3 px-4 py-3.5 text-start outline-none focus-visible:ring-2 focus-visible:ring-inset'
              onClick={() => props.onModelClick(model.model_name)}
            >
              <CatalogModelIcon
                icon={model.icon}
                vendorIcon={model.vendor_icon}
                vendorName={model.vendor_name}
                platformIcon={catalogModelPlatformIcon(model)}
                name={model.model_name}
                size={26}
              />
              <span className='min-w-0 flex-1 space-y-1.5'>
                <span className='block text-[0.9375rem] leading-snug font-semibold [overflow-wrap:anywhere]'>
                  {model.model_name}
                </span>
                <ModelPriceCell
                  model={getMarketPriceModel(model, props.platformPriceGroups)}
                  options={props.options}
                  showExpression={false}
                />
              </span>
              <ChevronRight
                aria-hidden
                className='text-muted-foreground/60 size-4 shrink-0'
              />
            </button>
          </li>
        ))}
      </ul>
      {hasMore && (
        <div ref={moreRef} className='flex justify-center'>
          <Button
            type='button'
            variant='outline'
            size='lg'
            onClick={() =>
              setLimit((current) => current + DEFAULT_PRICING_PAGE_SIZE)
            }
          >
            {t('Load more')}
          </Button>
        </div>
      )}
    </div>
  )
}
