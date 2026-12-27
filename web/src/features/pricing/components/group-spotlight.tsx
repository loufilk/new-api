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
import { GroupRate } from './group-rate'
import { MarketGroupIcon } from './market-group-icon'

export function GroupSpotlight(props: {
  group: string
  catalog?: MarketGroupCatalog
  ratio?: number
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

  return (
    <section
      aria-label={t('Selected group')}
      className='bg-card flex min-w-0 flex-col gap-3 rounded-xl border p-4 sm:flex-row sm:items-center sm:justify-between sm:gap-6'
    >
      <div className='min-w-0 space-y-1.5'>
        <div className='flex flex-wrap items-center gap-2'>
          <MarketGroupIcon meta={meta} size={18} />
          <h2 className='text-base font-semibold [overflow-wrap:anywhere]'>
            {marketGroupLabel(props.group, props.catalog)}
          </h2>
          {props.ratio != null && (
            <>
              <span className='sr-only'>
                {t('Multiplier')} {props.ratio}
              </span>
              <GroupRate ratio={props.ratio} className='text-sm leading-6' />
            </>
          )}
          <GroupCatalogBadges values={meta?.badges} />
          {successRate != null && (
            <span className='text-muted-foreground text-sm'>
              {t('24h success rate')}{' '}
              <span
                className={cn(
                  'font-medium tabular-nums',
                  getSuccessRateTextClass(successRate)
                )}
              >
                {formatUptimePct(successRate)}
              </span>
            </span>
          )}
        </div>
        {meta?.description && (
          <p className='text-muted-foreground text-sm leading-6'>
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
      <div className='flex shrink-0 items-center justify-between gap-1'>
        {canCreate && (
          <Button type='button' disabled={unavailable} onClick={createKey}>
            <KeyRound data-icon='inline-start' aria-hidden />
            {t('Create a key with this group')}
          </Button>
        )}
        <Button
          type='button'
          variant='ghost'
          size='icon'
          aria-label={t('Show all groups')}
          onClick={props.onClear}
        >
          <X aria-hidden />
        </Button>
      </div>
    </section>
  )
}
