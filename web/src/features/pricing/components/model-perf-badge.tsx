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
import { memo } from 'react'
import { useTranslation } from 'react-i18next'

import type {
  PerformanceSummary,
  SuccessRatePoint,
} from '@/features/performance-metrics/types'
import { toIntlLocale } from '@/i18n/languages'
import { cn } from '@/lib/utils'

import { marketMeasurements } from '../lib/market-measurements'
import { SuccessSamples } from './success-samples'

export type ModelPerfBadgeData = PerformanceSummary & {
  window_start?: number
  window_end?: number
  recent_success_series?: SuccessRatePoint[]
}
export interface ModelPerfBadgeProps extends React.HTMLAttributes<HTMLDivElement> {
  perf: ModelPerfBadgeData | undefined
}

export const ModelPerfBadge = memo(function ModelPerfBadge(
  props: ModelPerfBadgeProps
) {
  const { t, i18n } = useTranslation()
  const values = marketMeasurements(props.perf)
  const rows = [
    [t('Average latency'), values.latency],
    [t('Average TTFT'), values.ttft],
    ['TPS', values.tps],
    [t('Success rate'), values.success],
  ] as const
  const measured = rows.some(([, value]) => value)
  const start = props.perf?.window_start
  const end = props.perf?.window_end
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const windowTitle =
    start && end
      ? [start, end]
          .map((ts) => new Date(ts * 1000).toLocaleString(locale))
          .join(' – ')
      : undefined
  return (
    <div
      aria-label={t('Performance')}
      className={cn(
        'flex w-full min-w-0 flex-wrap items-end gap-2',
        props.className
      )}
    >
      <div className='min-w-0 flex-1 basis-full'>
        <div className='text-muted-foreground mb-2 flex flex-wrap items-center justify-between gap-1 text-xs'>
          <span title={windowTitle}>
            {t('24 hourly buckets, including the current hour')}
          </span>
          <SuccessSamples perf={props.perf} />
        </div>
        {!measured && (
          <p className='text-muted-foreground text-sm'>
            {t('Not enough requests yet to measure speed or success.')}
          </p>
        )}
        {measured && (
          <dl className='grid grid-cols-2 gap-2 @sm/market-card:grid-cols-4'>
            {rows.map(([label, value]) => (
              <div className='min-w-0' key={label}>
                <dt className='text-muted-foreground text-xs'>{label}</dt>
                <dd
                  className={cn(
                    'text-sm font-medium tabular-nums',
                    !value && 'text-muted-foreground'
                  )}
                >
                  {value ?? '–'}
                </dd>
              </div>
            ))}
          </dl>
        )}
      </div>
      {props.children}
    </div>
  )
})
