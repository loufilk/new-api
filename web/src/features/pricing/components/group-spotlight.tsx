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
import { useNavigate } from '@tanstack/react-router'
import { KeyRound, X } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { useKeyGroupHealth } from '@/features/keys/hooks/use-key-group-health'
import { stagePrivateMarketKeyDraft } from '@/features/keys/lib/market-key-draft'
import {
  formatUptimePct,
  getSuccessRateTextClass,
} from '@/features/performance-metrics/lib/format'
import { cn } from '@/lib/utils'

import { marketGroupLabel } from '../lib/market-groups'
import type { MarketGroupCatalog } from '../types'
import { GroupCatalogBadges } from './group-catalog-badges'
import { MarketGroupIcon } from './market-group-icon'

export function GroupSpotlight(props: {
  group: string
  catalog?: MarketGroupCatalog
  ratio?: number
  modelCount: number
  displayOnly?: boolean
  onClear: () => void
}) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const meta = props.catalog?.[props.group]
  const { result: health } = useKeyGroupHealth(
    props.displayOnly ? '' : props.group
  )
  const successRate = health.data?.success_rate
  const unavailable = health.data?.available === false
  // An anonymous visitor only sees price tiers, which cannot be put on a key
  // unless the server published them as a named line.
  const canCreate = !props.displayOnly || Boolean(meta?.public_line)

  const createKey = () => {
    if (meta?.exclusive) {
      stagePrivateMarketKeyDraft(props.group)
      void navigate({ to: '/keys', search: { create: true } })
      return
    }
    void navigate({
      to: '/keys',
      search: props.displayOnly
        ? { create: true, publicLine: props.group }
        : { create: true, group: props.group },
    })
  }

  const facts: Array<{ label: string; value: string; className?: string }> = []
  if (props.ratio != null) {
    facts.push({ label: t('Multiplier'), value: `×${props.ratio}` })
  }
  facts.push({ label: t('Models'), value: String(props.modelCount) })
  if (successRate != null) {
    facts.push({
      label: t('24h success rate'),
      value: formatUptimePct(successRate),
      className: getSuccessRateTextClass(successRate),
    })
  }

  return (
    <section
      aria-label={t('Selected group')}
      className='bg-card shadow-surface flex min-w-0 flex-col gap-5 rounded-3xl p-5 sm:p-6 lg:flex-row lg:items-center lg:justify-between'
    >
      <div className='flex min-w-0 items-start gap-4'>
        <span
          aria-hidden
          className='bg-muted flex size-12 shrink-0 items-center justify-center rounded-2xl'
        >
          <MarketGroupIcon meta={meta} size={24} />
        </span>
        <div className='min-w-0 space-y-1'>
          <div className='flex flex-wrap items-center gap-2'>
            <h2 className='text-xl leading-tight font-semibold tracking-[-0.02em] [overflow-wrap:anywhere]'>
              {marketGroupLabel(props.group, props.catalog)}
            </h2>
            <GroupCatalogBadges values={meta?.badges} />
          </div>
          {meta?.description && (
            <p className='text-muted-foreground max-w-prose text-sm leading-6'>
              {meta.description}
            </p>
          )}
          {unavailable && (
            <p className='text-destructive text-sm'>
              {t(
                'This group has no working channel right now. Choose another group.'
              )}
            </p>
          )}
        </div>
      </div>
      <div className='flex flex-wrap items-center gap-x-8 gap-y-4'>
        <dl className='flex flex-wrap gap-x-8 gap-y-3'>
          {facts.map((fact) => (
            <div key={fact.label}>
              <dt className='text-muted-foreground text-xs'>{fact.label}</dt>
              <dd
                className={cn(
                  'text-xl font-semibold tracking-[-0.02em] tabular-nums',
                  fact.className
                )}
              >
                {fact.value}
              </dd>
            </div>
          ))}
        </dl>
        <div className='flex items-center gap-2'>
          {canCreate && (
            <Button
              type='button'
              size='lg'
              disabled={unavailable}
              onClick={createKey}
            >
              <KeyRound data-icon='inline-start' aria-hidden />
              {t('Create a key with this group')}
            </Button>
          )}
          <Button
            type='button'
            variant='ghost'
            size='icon'
            className='rounded-full'
            aria-label={t('Show all groups')}
            onClick={props.onClear}
          >
            <X aria-hidden />
          </Button>
        </div>
      </div>
    </section>
  )
}
