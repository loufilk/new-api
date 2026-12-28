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
import { Link } from '@tanstack/react-router'
import dayjs from 'dayjs'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { Skeleton } from '@/components/ui/skeleton'
import { formatMinorMoney } from '@/features/agent-platform/lib/money'
import { getAdminOverview } from '@/features/dashboard/api'
import { useAuthSessionEpoch } from '@/hooks/use-auth-session-epoch'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, formatQuota } from '@/lib/format'
import {
  getServerErrorStatus,
  requireServerSuccess,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { OpenWork } from './open-work'

function Figure(props: { label: string; value: ReactNode; note: ReactNode }) {
  return (
    <div className='bg-card min-w-0 px-4 py-3.5 max-lg:last:col-span-2'>
      <dt className='text-muted-foreground truncate text-xs'>{props.label}</dt>
      <dd className='mt-1 truncate text-lg font-semibold tabular-nums sm:text-xl'>
        {props.value}
      </dd>
      {props.note != null && (
        <dd className='text-muted-foreground mt-1 truncate text-xs tabular-nums'>
          {props.note}
        </dd>
      )}
    </div>
  )
}

/** Site-wide figures and open work for the people who run the site. */
export function AdminOperationsPanel() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const user = useAuthStore((state) => state.auth.user)
  const epoch = useAuthSessionEpoch()
  const query = useQuery({
    queryKey: ['dashboard', 'admin-overview', epoch, user?.id, user?.role],
    gcTime: 0,
    // Recomputed per request so a page left open rolls over at midnight.
    queryFn: async () =>
      requireServerSuccess(
        await getAdminOverview(dayjs().startOf('day').unix())
      ).data,
    refetchInterval: 60_000,
    staleTime: 30_000,
    meta: { errorToast: false },
  })
  // A failed refresh keeps the last figures. Replacing them would also close
  // the review or payout form somebody is filling in below.
  const denied = [401, 403].includes(getServerErrorStatus(query.error) ?? 0)
  if (query.isError && (denied || !query.data)) {
    return (
      <ErrorState
        className='min-h-40'
        title={t('Failed to load site overview')}
        onRetry={() => void query.refetch()}
      />
    )
  }
  const data = query.data
  if (!data) {
    return <Skeleton className='h-44 w-full rounded-xl' />
  }

  const compare = (current: number, previous: number) => {
    if (previous <= 0) return t('No data for this time yesterday')
    const change = (current - previous) / previous
    return t('{{change}} vs. this time yesterday', {
      change: new Intl.NumberFormat(locale, {
        style: 'percent',
        maximumFractionDigits: 0,
        signDisplay: 'exceptZero',
      }).format(change),
    })
  }
  return (
    <section
      aria-label={t('Site today')}
      className='bg-card overflow-hidden rounded-xl border'
    >
      <div className='flex flex-wrap items-center justify-between gap-2 border-b px-4 py-3'>
        <h3 className='text-sm font-semibold'>{t('Site today')}</h3>
        <Link
          to='/channels'
          className='text-muted-foreground hover:text-foreground text-xs'
        >
          {t('{{enabled}} channels enabled, {{disabled}} disabled', {
            enabled: formatNumber(data.channels.enabled, locale),
            disabled: formatNumber(
              data.channels.manually_disabled + data.channels.auto_disabled,
              locale
            ),
          })}
        </Link>
      </div>
      <dl className='bg-border grid grid-cols-2 gap-px lg:grid-cols-5'>
        <Figure
          label={t('Consumption')}
          value={formatQuota(data.today.quota)}
          note={compare(data.today.quota, data.yesterday.quota)}
        />
        <Figure
          label={t('Requests')}
          value={formatNumber(data.today.requests, locale)}
          note={compare(data.today.requests, data.yesterday.requests)}
        />
        <Figure
          label={t('Active users')}
          value={formatNumber(data.today.users, locale)}
          note={compare(data.today.users, data.yesterday.users)}
        />
        <Figure
          label={t('Top-ups')}
          value={
            data.top_ups.length === 0
              ? formatNumber(0, locale)
              : data.top_ups.map((topUp) => (
                  <span
                    key={`${topUp.currency}-${topUp.exponent}`}
                    className='mb-1 block last:mb-0'
                  >
                    {topUp.currency
                      ? formatMinorMoney(
                          String(topUp.amount_minor),
                          topUp.currency,
                          topUp.exponent,
                          locale
                        )
                      : '—'}
                    <span className='text-muted-foreground mt-1 block text-xs font-normal'>
                      {t('{{count}} orders', { count: topUp.orders })}
                    </span>
                  </span>
                ))
          }
          note={
            data.top_ups.length === 0
              ? t('{{count}} orders', { count: 0 })
              : null
          }
        />
        <Figure
          label={t('Error logs')}
          value={data.errors === null ? '—' : formatNumber(data.errors, locale)}
          note={
            <Link
              to='/usage-logs/$section'
              params={{ section: 'common' }}
              search={{ type: ['5'] }}
              className='hover:text-foreground underline underline-offset-2'
            >
              {t('View errors')}
            </Link>
          }
        />
      </dl>
      {user && (
        <OpenWork
          key={epoch}
          overview={data}
          outdated={query.isError}
          user={user}
        />
      )}
    </section>
  )
}
