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
import { Gauge } from 'lucide-react'
import { useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Button } from '@/components/ui/button'
import { useApiInfo } from '@/features/dashboard/hooks/use-status-data'
import {
  getDefaultPingStatus,
  getLatencyColorClass,
  testUrlLatency,
} from '@/features/dashboard/lib/api-info'
import type { ApiInfoItem, PingStatusMap } from '@/features/dashboard/types'
import { cn } from '@/lib/utils'

import { PanelWrapper } from '../ui/panel-wrapper'

function LineRow(props: {
  item: ApiInfoItem
  latency: number | null
  testing: boolean
  failed: boolean
  recommended: boolean
}) {
  const { t } = useTranslation()
  let measurement = ''
  if (props.testing) measurement = t('Testing...')
  else if (props.failed) measurement = t('Not reachable')
  else if (props.latency != null) measurement = `${props.latency}${t('ms')}`
  return (
    <li className='flex items-center gap-3 px-4 py-3 sm:px-5'>
      <div className='min-w-0 flex-1'>
        <p className='flex flex-wrap items-center gap-x-2 gap-y-1 text-sm font-medium'>
          {props.item.route}
          {props.recommended && (
            <span className='bg-success/12 text-success rounded-full px-2 py-0.5 text-xs'>
              {t('Fastest for you')}
            </span>
          )}
        </p>
        <p
          className='text-muted-foreground mt-0.5 truncate text-sm'
          title={props.item.description}
        >
          {props.item.url}
        </p>
      </div>
      <span
        aria-live='polite'
        className={cn(
          'shrink-0 text-sm tabular-nums',
          props.latency != null && !props.testing
            ? getLatencyColorClass(props.latency)
            : 'text-muted-foreground'
        )}
      >
        {measurement}
      </span>
      <CopyButton
        value={props.item.url}
        variant='outline'
        size='sm'
        className='shrink-0 rounded-full px-3'
        tooltip={t('Copy URL')}
        aria-label={t('Copy URL')}
      >
        {t('Copy')}
      </CopyButton>
    </li>
  )
}

export function ApiInfoPanel() {
  const { t } = useTranslation()
  const { items, loading } = useApiInfo()
  const [results, setResults] = useState<PingStatusMap>({})
  const testing = Object.values(results).some((result) => result.testing)

  const testAll = useCallback(async () => {
    setResults(
      Object.fromEntries(
        items.map((item: ApiInfoItem) => [
          item.url,
          { latency: null, testing: true, error: false },
        ])
      )
    )
    await Promise.all(
      items.map(async (item: ApiInfoItem) => {
        const result = await testUrlLatency(item.url)
        setResults((previous) => ({ ...previous, [item.url]: result }))
      })
    )
  }, [items])

  const fastest = useMemo(() => {
    if (testing) return null
    let best: { url: string; latency: number } | null = null
    for (const [url, result] of Object.entries(results)) {
      if (result.latency == null) continue
      if (!best || result.latency < best.latency) {
        best = { url, latency: result.latency }
      }
    }
    return best?.url ?? null
  }, [results, testing])

  const ordered = useMemo(
    () =>
      fastest
        ? [...items].sort(
            (a: ApiInfoItem, b: ApiInfoItem) =>
              Number(b.url === fastest) - Number(a.url === fastest)
          )
        : items,
    [fastest, items]
  )

  return (
    <PanelWrapper
      title={t('API addresses')}
      description={t(
        'Speed is measured from this browser. A command-line tool may take a different route.'
      )}
      loading={loading}
      empty={!items.length}
      emptyMessage={t('No API routes configured')}
      height='h-40'
      contentClassName='p-0 sm:p-0'
      headerActions={
        items.length > 0 && (
          <Button
            type='button'
            variant='secondary'
            size='sm'
            className='shrink-0 rounded-full px-3'
            disabled={testing}
            onClick={() => void testAll()}
          >
            <Gauge data-icon='inline-start' aria-hidden />
            {testing ? t('Testing...') : t('Find the fastest')}
          </Button>
        )
      }
    >
      <ul className='divide-border/70 divide-y border-t'>
        {ordered.map((item: ApiInfoItem) => {
          const result = results[item.url] ?? getDefaultPingStatus()
          return (
            <LineRow
              key={item.url}
              item={item}
              latency={result.latency}
              testing={result.testing}
              failed={result.error}
              recommended={item.url === fastest}
            />
          )
        })}
      </ul>
    </PanelWrapper>
  )
}
