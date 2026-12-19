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
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Progress } from '@/components/ui/progress'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { formatBytes, type PerformanceStats } from './performance-shared'

type RequestBodyMemoryTileProps = {
  cacheStats: PerformanceStats['cache_stats']
}

export function RequestBodyMemoryTile(props: RequestBodyMemoryTileProps) {
  const { t } = useTranslation()
  const used = props.cacheStats?.current_memory_usage_bytes ?? 0
  const budget = props.cacheStats?.memory_budget_bytes

  // An older gateway reports no budget at all: show the size alone.
  let size = formatBytes(used)
  if (budget === 0) size = `${size} / ${t('Unlimited')}`
  if (budget != null && budget > 0) size = `${size} / ${formatBytes(budget)}`

  return (
    <div className='space-y-2 rounded-lg border p-4'>
      <p className='text-sm font-medium'>{t('Request Body Memory Cache')}</p>
      {budget != null && budget > 0 && (
        <Progress
          aria-label={t('Request Body Memory Cache')}
          value={Math.min(100, Math.round((used / budget) * 100))}
        />
      )}
      <div className='text-muted-foreground flex justify-between text-xs'>
        <span>
          {t('Current Cache Size')}: {size}
        </span>
        <span>
          {t('Active Cache Count')}:{' '}
          {props.cacheStats?.active_memory_buffers ?? 0}
        </span>
      </div>
      <StatusBadge variant='neutral' copyable={false}>
        {t('Memory Hits')}: {props.cacheStats?.memory_cache_hits ?? 0}
      </StatusBadge>
    </div>
  )
}

type SystemMemoryTileProps = {
  memoryStats: NonNullable<PerformanceStats['memory_stats']>
}

export function SystemMemoryTile(props: SystemMemoryTileProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const goMemoryLimit = props.memoryStats.go_memory_limit
  const gcCpuUsage = props.memoryStats.gc_cpu_usage

  return (
    <div className='rounded-lg border p-4'>
      <p className='mb-2 text-sm font-medium'>{t('System Memory Stats')}</p>
      <div className='grid grid-cols-2 gap-2 text-xs md:grid-cols-5'>
        <div>
          <span className='text-muted-foreground'>
            {t('Allocated Memory')}:
          </span>{' '}
          {formatBytes(props.memoryStats.alloc)}
        </div>
        <div>
          <span className='text-muted-foreground'>{t('Total Allocated')}:</span>{' '}
          {formatBytes(props.memoryStats.total_alloc)}
        </div>
        <div>
          <span className='text-muted-foreground'>{t('System Memory')}:</span>{' '}
          {formatBytes(props.memoryStats.sys)}
        </div>
        <div>
          <span className='text-muted-foreground'>{t('GC Count')}:</span>{' '}
          {props.memoryStats.num_gc}
        </div>
        <div>
          <span className='text-muted-foreground'>Goroutines:</span>{' '}
          {props.memoryStats.num_goroutine}
        </div>
        {goMemoryLimit != null && (
          <div>
            <span className='text-muted-foreground'>
              {t('Go Memory Usage')}:
            </span>{' '}
            {goMemoryLimit > 0
              ? t('{{percent}}% of {{limit}}', {
                  percent: formatNumber(
                    props.memoryStats.go_memory_usage ?? 0,
                    locale
                  ),
                  limit: formatBytes(goMemoryLimit),
                })
              : t('GOMEMLIMIT not set')}
          </div>
        )}
        {gcCpuUsage != null && (
          <div>
            <span className='text-muted-foreground'>{t('GC CPU Usage')}:</span>{' '}
            {formatNumber(gcCpuUsage, locale)}%
          </div>
        )}
      </div>
    </div>
  )
}
