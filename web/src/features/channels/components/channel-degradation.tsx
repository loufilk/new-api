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
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'
import { formatNumber } from '@/lib/format'
import { requireServerSuccess } from '@/lib/server-error-message'

type Observation = {
  channel_id: number
  group: string
  model: string
  samples: number
  p50: number
  baseline: number
  drop: number
  seconds: number
  base_seconds: number
  mismatches: number
  invalid_declarations: number
  statistical_state: Exclude<Observation['state'], 'mismatch'>
  statistical_severity: Observation['severity']
  state:
    | 'mismatch'
    | 'insufficient'
    | 'observing'
    | 'confirmed'
    | 'held'
    | 'normal'
  severity: 'none' | 'yellow' | 'red'
}
type Report = { start: number; end: number; rows: Observation[] }

export function ChannelDegradation(props: {
  onOpenChange: (open: boolean) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const number = (value: number) => formatNumber(value, locale)
  const [search, setSearch] = useState('')
  const [page, setPage] = useState(1)
  const query = useQuery({
    queryKey: ['channel-degradation'],
    queryFn: async ({ signal }) => {
      const result = await api.get<{ success: boolean; data: Report }>(
        '/api/channel/degradation',
        { signal }
      )
      return requireServerSuccess(result.data).data
    },
    retry: false,
    gcTime: 0,
    refetchInterval: 15 * 60 * 1000,
    meta: { errorToast: false },
  })
  const states = {
    mismatch: t('Upstream model mismatch'),
    insufficient: t('Insufficient samples or peers'),
    observing: t('Suspected · observing'),
    confirmed: t('Suspected · two rounds'),
    held: t('Suspected · awaiting recovery'),
    normal: t('Healthy'),
  }
  const severity = { none: '', yellow: t('Warning'), red: t('High') }
  const variants = {
    none: 'outline',
    yellow: 'warning',
    red: 'destructive',
  } as const
  const report = query.data
  const filter = search.trim().toLowerCase()
  const rows =
    report?.rows.filter((row) =>
      [row.model, row.group, String(row.channel_id)].some((item) =>
        item.toLowerCase().includes(filter)
      )
    ) ?? []
  const pages = Math.ceil(rows.length / 50)
  const current = Math.min(page, Math.max(1, pages))
  return (
    <Dialog
      open
      onOpenChange={props.onOpenChange}
      title={t('Degradation detection')}
      contentClassName='sm:max-w-6xl'
      bodyClassName='space-y-3'
      description={t(
        'Computed on demand through the last completed 15-minute interval. Over 240 minutes, compare groups with 20+ samples per channel and model across at least two channels. Use the higher of two medians or P75. Two rounds at ≥35% suggest degradation. Recovery below 20%. Red for a mismatch or a suspected drop with ≥50% loss or ≥20% shorter duration.'
      )}
    >
      {query.isPending && <LoadingState />}
      {query.isError && (
        <ErrorState
          title={t('Channel quality query failed')}
          onRetry={() => void query.refetch()}
        />
      )}
      {report && !query.isError && (
        <>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <span className='text-muted-foreground text-sm'>
              {new Date(report.start * 1000).toLocaleString(locale)} –{' '}
              {new Date(report.end * 1000).toLocaleString(locale)}
            </span>
            <Input
              type='search'
              aria-label={t('Search')}
              placeholder={[t('Model'), t('Channel ID'), t('Group')].join(
                ' / '
              )}
              className='sm:max-w-xs'
              value={search}
              onChange={(event) => {
                setPage(1)
                setSearch(event.target.value)
              }}
            />
          </div>
          <StaticDataTable
            data={rows.slice((current - 1) * 50, current * 50)}
            emptyContent={
              filter
                ? t('No matching results')
                : t('Insufficient samples or peers')
            }
            columns={[
              {
                id: 'status',
                header: t('Status'),
                cell: (r) => (
                  <div className='flex items-center gap-1'>
                    <Badge variant={variants[r.severity]}>
                      {states[r.state]}
                    </Badge>
                    {severity[r.severity]}
                    {r.state === 'mismatch' && r.statistical_state && (
                      <Badge variant={variants[r.statistical_severity]}>
                        {states[r.statistical_state]}
                      </Badge>
                    )}
                  </div>
                ),
              },
              {
                id: 'model',
                header: t('Model'),
                cell: (r) => (
                  <span className='block max-w-56 break-all whitespace-normal'>
                    {r.model}
                  </span>
                ),
              },
              {
                id: 'channel',
                header: t('Channel ID'),
                cell: (r) => r.channel_id,
              },
              { id: 'group', header: t('Group'), cell: (r) => r.group || '—' },
              {
                id: 'samples',
                header: t('Samples'),
                cell: (r) => number(r.samples),
              },
              {
                id: 'output',
                header: `${t('Output tokens')} · P50`,
                cell: (r) => (r.samples ? number(r.p50) : '—'),
              },
              {
                id: 'baseline',
                header: t('Peer baseline'),
                cell: (r) => (r.baseline ? number(r.baseline) : '—'),
              },
              {
                id: 'drop',
                header: t('Output drop'),
                cell: (r) => (r.baseline ? `${number(r.drop)}%` : '—'),
              },
              {
                id: 'duration',
                header: t('Duration vs peers (s)'),
                cell: (r) =>
                  r.baseline
                    ? `${number(r.seconds)} / ${number(r.base_seconds)}`
                    : '—',
              },
              {
                id: 'mismatch',
                header: t('Upstream model mismatch'),
                cell: (r) => number(r.mismatches),
              },
              {
                id: 'invalid',
                header: t('Invalid model declarations'),
                cell: (r) => number(r.invalid_declarations),
              },
            ]}
          />
          {pages > 1 && (
            <div className='flex items-center justify-between'>
              <span>
                {t('Page {{current}} of {{total}}', {
                  current: number(current),
                  total: number(pages),
                })}
              </span>
              <div className='flex gap-2'>
                <Button
                  variant='outline'
                  size='sm'
                  disabled={current === 1}
                  onClick={() => setPage(current - 1)}
                >
                  {t('Previous')}
                </Button>
                <Button
                  variant='outline'
                  size='sm'
                  disabled={current === pages}
                  onClick={() => setPage(current + 1)}
                >
                  {t('Next')}
                </Button>
              </div>
            </div>
          )}
        </>
      )}
    </Dialog>
  )
}
