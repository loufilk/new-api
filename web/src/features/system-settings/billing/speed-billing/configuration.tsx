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

import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { Badge } from '@/components/ui/badge'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { SpeedBillingPool, SpeedBillingStatus } from './api'

export function SpeedBillingConfiguration(props: {
  status: SpeedBillingStatus
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const data = props.status
  const rows = [
    [
      t('Output estimation cap'),
      `${formatNumber(data.configuration.output_estimate_tokens, locale)} ${t('Tokens')}`,
    ],
    [t('Settlement workers'), formatNumber(data.configuration.workers, locale)],
    [
      t('Maximum events per batch'),
      formatNumber(data.configuration.batch_size, locale),
    ],
    [
      t('Batch interval'),
      `${formatNumber(data.configuration.flush_interval_ms, locale)} ms`,
    ],
    [
      t('Balance cache lifetime'),
      `${formatNumber(data.configuration.balance_cache_ms, locale)} ms`,
    ],
    [
      t('Hold lifetime'),
      `${formatNumber(data.configuration.hold_ttl_seconds, locale)} s`,
    ],
    [
      t('Approximate stream limit'),
      formatNumber(data.configuration.stream_max_length, locale),
    ],
  ] as const
  const pools = [
    { name: t('Primary database'), pool: data.main_pool },
    { name: t('Log database'), pool: data.log_pool },
  ]
  const columns: StaticDataTableColumn<{
    name: string
    pool: SpeedBillingPool | null
  }>[] = [
    { id: 'name', header: t('Connection pool'), cell: (row) => row.name },
    {
      id: 'limit',
      header: t('Limit'),
      cell: (row) => {
        if (!row.pool) return '—'
        return row.pool.max_open === 0
          ? t('Unlimited')
          : formatNumber(row.pool.max_open, locale)
      },
    },
    {
      id: 'open',
      header: t('Open'),
      cell: (row) => (row.pool ? formatNumber(row.pool.open, locale) : '—'),
    },
    {
      id: 'in_use',
      header: t('In use'),
      cell: (row) => (row.pool ? formatNumber(row.pool.in_use, locale) : '—'),
    },
    {
      id: 'waits',
      header: t('Wait count'),
      cell: (row) =>
        row.pool ? formatNumber(row.pool.wait_count, locale) : '—',
    },
    {
      id: 'wait_time',
      header: t('Wait time (ms)'),
      cell: (row) =>
        row.pool ? formatNumber(row.pool.wait_duration_ms, locale) : '—',
    },
  ]
  return (
    <div className='grid items-start gap-4 lg:grid-cols-2'>
      <Card>
        <CardHeader>
          <CardTitle>{t('Active configuration')}</CardTitle>
          <CardDescription>
            {t(
              'These values are loaded from the running process. Change environment settings and restart the affected nodes to update them.'
            )}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <dl className='divide-y'>
            {rows.map(([label, value]) => (
              <div
                key={label}
                className='flex items-start justify-between gap-4 py-2.5'
              >
                <dt className='text-muted-foreground text-sm'>{label}</dt>
                <dd className='shrink-0 text-sm font-medium tabular-nums'>
                  {value}
                </dd>
              </div>
            ))}
          </dl>
          <p className='text-muted-foreground mt-3 text-xs'>
            {t(
              'The output estimate only reserves funds; the provider output limit and actual usage price are unchanged.'
            )}
          </p>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t('Storage and connection pools')}</CardTitle>
          <CardDescription>
            {t('Storage configuration and pool counters for this node.')}
          </CardDescription>
        </CardHeader>
        <CardContent className='space-y-4'>
          <dl className='grid grid-cols-2 gap-x-4 gap-y-3 text-sm'>
            <dt className='text-muted-foreground'>{t('Primary database')}</dt>
            <dd className='text-right font-medium'>
              {data.storage.main_database_type}
            </dd>
            <dt className='text-muted-foreground'>{t('Log database')}</dt>
            <dd className='text-right font-medium'>
              {data.storage.log_database_type}
            </dd>
            <dt className='text-muted-foreground'>
              {t('Separate log connection')}
            </dt>
            <dd className='text-right'>
              {data.storage.log_database_separate ? t('Yes') : t('No')}
            </dd>
            <dt className='text-muted-foreground'>Redis</dt>
            <dd className='text-right'>
              {data.storage.redis_enabled ? t('Enabled') : t('Disabled')}
            </dd>
            <dt className='text-muted-foreground'>
              {t('Legacy accounting shadow projection')}
            </dt>
            <dd className='text-right'>
              {data.storage.shadow_projection_enabled
                ? t('Enabled')
                : t('Disabled')}
            </dd>
          </dl>
          <Badge
            className='h-auto max-w-full whitespace-normal'
            variant={
              data.storage.log_database_type === 'clickhouse'
                ? 'secondary'
                : 'outline'
            }
          >
            {data.storage.log_database_type === 'clickhouse'
              ? t('ClickHouse log storage configured')
              : t('ClickHouse log storage not configured')}
          </Badge>
          <StaticDataTable
            data={pools}
            columns={columns}
            getRowKey={(row) => row.name}
            tableClassName='min-w-[32rem]'
            tableProps={{
              'aria-label': t('Billing database connection pools'),
            }}
          />
          <p className='text-muted-foreground text-xs'>
            {t(
              'Connection pools can share the same database. These counters do not measure ClickHouse query latency.'
            )}
          </p>
        </CardContent>
      </Card>
    </div>
  )
}
