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
import { Gauge, HeartPulse, Timer } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { IconBadge, type IconBadgeTone } from '@/components/ui/icon-badge'
import { Skeleton } from '@/components/ui/skeleton'
import { PerformanceUnavailable } from '@/features/dashboard/components/ui/performance-unavailable'
import { usePerformanceSummary } from '@/features/dashboard/hooks/use-performance-summary'
import {
  formatLatency,
  formatThroughput,
  formatUptimePct,
  getSuccessRateDotClass,
  getSuccessRateTextClass,
} from '@/features/performance-metrics/lib/format'
import type { PerfModelSummary } from '@/features/performance-metrics/types'
import { cn } from '@/lib/utils'

const TOP_MODEL_LIMIT = 6

export function PerformanceOverview() {
  return <DashboardPerformance inline />
}

export function PerformanceHealthPanel() {
  return <DashboardPerformance />
}

function DashboardPerformance({ inline = false }: { inline?: boolean }) {
  const { t } = useTranslation()
  const metricsQuery = usePerformanceSummary()

  const topModels = metricsQuery.data?.models?.slice(0, TOP_MODEL_LIMIT) ?? []
  const summary = metricsQuery.data?.summary
  const loading = metricsQuery.isLoading
  const hasData = topModels.length > 0

  if (metricsQuery.panelError) {
    return (
      <PerformanceUnavailable
        error={metricsQuery.panelError}
        retrying={metricsQuery.isFetching}
        onRetry={() => {
          void metricsQuery.refetch()
        }}
      />
    )
  }

  const uptime = summary?.success_rate ?? Number.NaN
  const metrics = [
    {
      icon: HeartPulse,
      tone: 'success',
      label: t('Success rate'),
      value: formatUptimePct(uptime),
      valueClassName: getSuccessRateTextClass(uptime),
    },
    {
      icon: Timer,
      tone: 'warning',
      label: t('Average latency'),
      value: formatLatency(summary?.avg_latency_ms ?? 0),
    },
    {
      icon: Gauge,
      tone: 'info',
      label: t('Throughput'),
      value: formatThroughput(summary?.avg_tps ?? 0),
    },
  ] as const
  if (inline) {
    if (!loading && !hasData) {
      return (
        <div className='text-muted-foreground overflow-hidden rounded-lg border px-4 py-3 text-center text-xs'>
          {t('No performance data available')}
        </div>
      )
    }

    return (
      <div className='overflow-hidden rounded-lg border'>
        <div className='flex flex-wrap items-center gap-x-5 gap-y-2.5 px-4 py-2.5 sm:px-5 sm:py-3'>
          {/* Title */}
          <div className='flex items-center gap-1.5'>
            <IconBadge tone='success' size='xs'>
              <HeartPulse />
            </IconBadge>
            <span className='text-xs font-semibold whitespace-nowrap'>
              {t('Performance health')}
            </span>
          </div>

          {/* Separator */}
          <div className='bg-border hidden h-4 w-px sm:block' />

          {/* 3 KPI inline metrics */}
          {loading ? (
            <div className='flex flex-wrap items-center gap-x-5 gap-y-2'>
              {['success', 'latency', 'throughput'].map((key) => (
                <div key={key} className='flex items-center gap-1.5'>
                  <Skeleton className='h-3 w-14' />
                  <Skeleton className='h-4 w-16' />
                </div>
              ))}
            </div>
          ) : (
            <div className='flex flex-wrap items-center gap-x-5 gap-y-2'>
              {metrics.map((metric) => (
                <InlineMetric key={metric.tone} {...metric} />
              ))}
            </div>
          )}

          {/* Separator */}
          <div className='bg-border hidden h-4 w-px lg:block' />

          {/* Top models inline badges */}
          {!loading && hasData && (
            <div className='flex flex-wrap items-center gap-1.5'>
              {topModels.map((model) => (
                <ModelBadge key={model.model_name} model={model} />
              ))}
            </div>
          )}
        </div>
      </div>
    )
  }
  return (
    <section className='bg-card h-full overflow-hidden rounded-2xl border shadow-xs'>
      <div className='flex items-center gap-2 border-b px-4 py-3 sm:px-5'>
        <IconBadge tone='success' size='sm'>
          <HeartPulse />
        </IconBadge>
        <h3 className='text-sm font-semibold'>{t('Performance health')}</h3>
        <span className='text-muted-foreground ml-auto text-xs'>
          {t('Performance metrics for the last 24 hours')}
        </span>
      </div>

      <div className='space-y-3 p-4 sm:p-5'>
        <div className='grid grid-cols-3 gap-2'>
          {metrics.map((metric) => (
            <MetricCell key={metric.tone} {...metric} loading={loading} />
          ))}
        </div>

        {loading ? (
          <div className='space-y-1'>
            {['success', 'latency', 'throughput'].map((key) => (
              <Skeleton key={key} className='h-5 w-full rounded' />
            ))}
          </div>
        ) : (
          hasData && (
            <div>
              <span className='text-muted-foreground mb-1 block text-[11px] font-medium'>
                {t('Top models by traffic')}
              </span>
              <div className='grid grid-cols-1 gap-x-4 sm:grid-cols-2'>
                {topModels.map((model) => (
                  <div
                    key={model.model_name}
                    className='flex items-center justify-between gap-2 rounded px-1.5 py-1'
                  >
                    <span className='min-w-0 flex-1 truncate font-mono text-[11px]'>
                      {model.model_name}
                    </span>
                    <span className='inline-flex shrink-0 items-center gap-1'>
                      <span
                        className={cn(
                          'size-1.5 rounded-full',
                          getSuccessRateDotClass(model.success_rate)
                        )}
                        aria-hidden='true'
                      />
                      <span
                        className={cn(
                          'font-mono text-[11px] font-semibold tabular-nums',
                          getSuccessRateTextClass(model.success_rate)
                        )}
                      >
                        {formatUptimePct(model.success_rate)}
                      </span>
                    </span>
                  </div>
                ))}
              </div>
            </div>
          )
        )}
      </div>
    </section>
  )
}

type MetricProps = {
  icon: React.ComponentType<{ className?: string }>
  label: string
  value: string
  valueClassName?: string
  tone: IconBadgeTone
}

function InlineMetric(props: MetricProps) {
  const Icon = props.icon

  return (
    <div className='flex items-center gap-1.5'>
      <IconBadge tone={props.tone} size='xs'>
        <Icon />
      </IconBadge>
      <span className='text-muted-foreground text-[11px]'>{props.label}</span>
      <span
        className={cn(
          'font-mono text-xs font-semibold tabular-nums',
          props.valueClassName
        )}
      >
        {props.value}
      </span>
    </div>
  )
}

function ModelBadge(props: { model: PerfModelSummary }) {
  const model = props.model

  return (
    <span className='bg-muted/50 inline-flex items-center gap-1.5 rounded-full px-2.5 py-1'>
      <span className='max-w-[10rem] truncate font-mono text-[11px]'>
        {model.model_name}
      </span>
      <span
        className={cn(
          'size-1.5 rounded-full',
          getSuccessRateDotClass(model.success_rate)
        )}
        aria-hidden='true'
      />
      <span
        className={cn(
          'font-mono text-[11px] font-semibold tabular-nums',
          getSuccessRateTextClass(model.success_rate)
        )}
      >
        {formatUptimePct(model.success_rate)}
      </span>
    </span>
  )
}

function MetricCell(props: MetricProps & { loading: boolean }) {
  const Icon = props.icon
  return (
    <div className='bg-muted/40 rounded-xl px-3 py-2.5'>
      <div className='text-muted-foreground flex items-center gap-1.5 text-[11px] font-medium'>
        <IconBadge tone={props.tone} size='xs'>
          <Icon />
        </IconBadge>
        <span className='truncate'>{props.label}</span>
      </div>
      {props.loading ? (
        <Skeleton className='mt-1.5 h-5 w-16' />
      ) : (
        <div
          className={cn(
            'mt-1.5 font-mono text-sm font-semibold tabular-nums',
            props.valueClassName
          )}
        >
          {props.value}
        </div>
      )}
    </div>
  )
}
