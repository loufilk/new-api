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
import { type ReactNode, useSyncExternalStore } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
} from '@/components/ui/card'
import { toIntlLocale } from '@/i18n/languages'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { SettingsPageFrame } from '../../components/settings-page'
import { getClickHouseStatus } from './api'
import {
  FAILED_PAGE_READ,
  SUCCESSFUL_PAGE_READ,
  noReadFreshness,
} from './page-read-freshness'

export function ClickHouseAdminPage() {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  if (user?.role !== ROLE.SUPER_ADMIN) return null

  return (
    <SettingsPageFrame title={t('ClickHouse')}>
      <ClickHouseStatus key={user.id} userId={user.id} />
    </SettingsPageFrame>
  )
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className='grid grid-cols-2 gap-3 py-2 text-sm wrap-anywhere'>
      <dt className='text-muted-foreground'>{label}</dt>
      <dd className='text-end font-medium tabular-nums'>{children}</dd>
    </div>
  )
}

function ClickHouseStatus({ userId }: { userId: number }) {
  const { t, i18n } = useTranslation()
  const query = useQuery({
    queryKey: ['clickhouse-admin-status', userId],
    queryFn: ({ signal }) => getClickHouseStatus(signal),
    gcTime: 0,
    staleTime: 0,
    retry: false,
    refetchOnMount: 'always',
    refetchOnReconnect: false,
    refetchOnWindowFocus: false,
    meta: { errorToast: false, redirectOnInternalServerError: false },
  })

  const freshness = query.data?.readFreshness ?? noReadFreshness
  const freshReads = useSyncExternalStore(
    freshness.subscribe,
    freshness.getSnapshot,
    noReadFreshness.getSnapshot
  )

  if (query.isError) {
    return (
      <div role='alert'>
        <ErrorState
          title={t('Failed to load ClickHouse status')}
          onRetry={() => void query.refetch()}
        />
      </div>
    )
  }

  if (!query.isFetchedAfterMount || !query.data) {
    return <LoadingState message={t('Loading...')} />
  }

  const {
    sampled_at: sampledAt,
    display_logs: logs,
    analytics_export: analytics,
  } = query.data
  const successAt =
    (freshReads & SUCCESSFUL_PAGE_READ) !== 0
      ? logs?.last_successful_page_read_at
      : undefined
  const failureAt =
    (freshReads & FAILED_PAGE_READ) !== 0
      ? logs?.last_failed_page_read_at
      : undefined
  const unknown = t('Unknown')
  const showFlag = (
    value: boolean | null | undefined,
    yes: string,
    no: string
  ) => {
    if (value == null) {
      return unknown
    }
    return value ? yes : no
  }
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const formatNumber = new Intl.NumberFormat(locale)
  const formatDuration = new Intl.NumberFormat(locale, {
    style: 'unit',
    unit: 'millisecond',
  })
  const formatDate = new Intl.DateTimeFormat(locale, {
    dateStyle: 'medium',
    timeStyle: 'medium',
  })
  function showRetention(days?: number | null) {
    if (days == null) {
      return unknown
    }
    return days === 0 ? t('Disabled') : formatNumber.format(days)
  }

  function showDuration(milliseconds?: number | null) {
    if (milliseconds == null) return unknown
    return milliseconds === 0
      ? `<${formatDuration.format(1)}`
      : formatDuration.format(milliseconds)
  }
  function showTime(value?: string | null) {
    return value ? (
      <time dateTime={value}>{formatDate.format(new Date(value))}</time>
    ) : (
      unknown
    )
  }

  const databases = new Map<string, string>([
    ['clickhouse', 'ClickHouse'],
    ['postgresql', 'PostgreSQL'],
    ['postgres', 'PostgreSQL'],
    ['sqlite', 'SQLite'],
    ['mysql', 'MySQL'],
  ])
  // The current endpoint does not observe the separate export worker.
  let connection = unknown
  if (logs?.connection_state === 'not_configured') {
    connection = t('ClickHouse log storage not configured')
  } else if (sampledAt && logs?.connection_state === 'reachable') {
    connection = t('Reachable')
  } else if (sampledAt && logs?.connection_state === 'unavailable') {
    connection = t('Unavailable')
  }

  return (
    <div className='min-w-0 space-y-4'>
      <div className='flex flex-wrap items-center justify-between gap-3'>
        <p className='text-muted-foreground text-sm'>
          {t('Status for this node only')}
        </p>
        <Button
          variant='outline'
          size='sm'
          disabled={query.isFetching}
          onClick={() => void query.refetch()}
        >
          {t('Refresh status')}
        </Button>
      </div>
      <div
        className='grid items-start gap-4 lg:grid-cols-2'
        aria-busy={query.isFetching}
      >
        <Card className='min-w-0'>
          <CardHeader>
            <h2 className='font-semibold'>{t('Usage log storage')}</h2>
            <CardDescription>
              {t('Connection checks do not verify writes or retention.')}
              {logs?.backend === 'clickhouse' && (
                <span className='block'>
                  {t(
                    'Read timestamps cover recent history on this node, not current connectivity. Read timeouts are included; cancellations are not.'
                  )}
                </span>
              )}
            </CardDescription>
          </CardHeader>
          <CardContent>
            <dl className='divide-y'>
              <Fact label={t('Log database')}>
                {databases.get(logs?.backend ?? '') ?? unknown}
              </Fact>
              <Fact label={t('Separate log connection')}>
                {showFlag(logs?.separate_database, t('Yes'), t('No'))}
              </Fact>
              <Fact label={t('Log connection status')}>{connection}</Fact>
              <Fact label={t('Last log connection check')}>
                {showTime(sampledAt)}
              </Fact>
              {logs?.backend === 'clickhouse' && (
                <>
                  <Fact
                    label={t(
                      'Last observed successful read for the admin logs page'
                    )}
                  >
                    {showTime(successAt)}
                  </Fact>
                  <Fact label={t('Last successful log page query duration')}>
                    {successAt
                      ? showDuration(logs.last_successful_page_read_duration_ms)
                      : unknown}
                  </Fact>
                  <Fact
                    label={t(
                      'Last observed failed read for the admin logs page'
                    )}
                  >
                    {showTime(failureAt)}
                  </Fact>
                </>
              )}
              <Fact label={t('Configured retention (days)')}>
                {showRetention(logs?.retention_days)}
              </Fact>
            </dl>
          </CardContent>
        </Card>
        <Card className='min-w-0'>
          <CardHeader>
            <h2 className='font-semibold'>{t('Billing analytics export')}</h2>
            <CardDescription>
              {t('PostgreSQL remains the source of truth for billing.')}
              <span className='block'>
                {t(
                  'Log reads and the producer setting do not confirm delivery. Unknown does not mean the queue is empty or reconciliation passed.'
                )}
              </span>
            </CardDescription>
          </CardHeader>
          <CardContent>
            <dl className='divide-y'>
              <Fact label={t('PostgreSQL billing event producer')}>
                {showFlag(
                  analytics?.pg_producer_enabled,
                  t('Enabled'),
                  t('Disabled')
                )}
              </Fact>
              <Fact label={t('Export worker status')}>{unknown}</Fact>
              {/* No independently bound export observation is available. */}
              <Fact label={t('Pending exports')}>{unknown}</Fact>
              <Fact label={t('Last successful export')}>{unknown}</Fact>
              {/* This node has no qualified reconciliation observer. */}
              <Fact label={t('Reconciliation status')}>{unknown}</Fact>
              <Fact label={t('Last reconciliation check')}>{unknown}</Fact>
            </dl>
          </CardContent>
        </Card>
      </div>
    </div>
  )
}
