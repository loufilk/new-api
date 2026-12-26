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
import { Link, type LinkProps } from '@tanstack/react-router'
import dayjs from 'dayjs'
import { ChevronRight, CircleAlert, CircleCheck } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import { formatMinorMoney } from '@/features/agent-platform/lib/money'
import { getAdminOverview } from '@/features/dashboard/api'
import type { AdminOverview } from '@/features/dashboard/types'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, formatQuota } from '@/lib/format'
import { ROLE } from '@/lib/roles'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

type AttentionItem = {
  key: string
  label: string
  detail?: string
  link?: Pick<LinkProps, 'to' | 'params' | 'search'>
}

function Figure(props: { label: string; value: ReactNode; note: ReactNode }) {
  return (
    <div className='bg-card min-w-0 px-4 py-3.5 max-lg:last:col-span-2'>
      <dt className='text-muted-foreground truncate text-xs'>{props.label}</dt>
      <dd className='mt-1 truncate text-xl font-semibold tabular-nums'>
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

function AttentionRow(props: { item: AttentionItem }) {
  const content = (
    <>
      <CircleAlert className='text-warning size-4 shrink-0' aria-hidden />
      <span className='min-w-0 flex-1 text-sm'>
        {props.item.label}
        {props.item.detail && (
          <span className='text-muted-foreground ms-2 text-xs tabular-nums'>
            {props.item.detail}
          </span>
        )}
      </span>
    </>
  )
  const className = 'flex min-h-11 items-center gap-2.5 px-4 py-2'
  if (!props.item.link) return <li className={className}>{content}</li>
  return (
    <li>
      <Link
        {...props.item.link}
        className={`${className} hover:bg-muted/50 focus-visible:ring-ring outline-none focus-visible:ring-2 focus-visible:ring-inset`}
      >
        {content}
        <ChevronRight
          className='text-muted-foreground size-4 shrink-0'
          aria-hidden
        />
      </Link>
    </li>
  )
}

/** Site-wide figures and open work for the people who run the site. */
export function AdminOperationsPanel() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const isRoot =
    useAuthStore((state) => state.auth.user?.role) === ROLE.SUPER_ADMIN
  const query = useQuery({
    queryKey: ['dashboard', 'admin-overview'],
    // Recomputed per request so a page left open rolls over at midnight.
    queryFn: async () =>
      requireServerSuccess(
        await getAdminOverview(dayjs().startOf('day').unix())
      ).data,
    refetchInterval: 60_000,
    staleTime: 30_000,
    meta: { errorToast: false },
  })
  if (query.isError && !query.data) {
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
  const attention = attentionItems(data)

  function attentionItems(overview: AdminOverview): AttentionItem[] {
    const items: AttentionItem[] = []
    if (overview.billing_failed) {
      items.push({
        key: 'billing',
        label: t('{{count}} charges failed and are waiting for replay', {
          count: overview.billing_failed,
        }),
        link: isRoot
          ? {
              to: '/system-settings/billing/$section',
              params: { section: 'speed' },
            }
          : undefined,
      })
    }
    if (overview.channels.auto_disabled > 0) {
      items.push({
        key: 'channels',
        label: t('{{count}} channels were disabled automatically', {
          count: overview.channels.auto_disabled,
        }),
        link: { to: '/channels', search: { status: ['disabled'] } },
      })
    }
    if (overview.tickets_awaiting_reply > 0) {
      items.push({
        key: 'tickets',
        label: t('{{count}} support tickets are waiting for a reply', {
          count: overview.tickets_awaiting_reply,
        }),
        link: { to: '/support' },
      })
    }
    if (overview.arrears.users > 0) {
      items.push({
        key: 'arrears',
        label: t('{{count}} accounts have a negative balance', {
          count: overview.arrears.users,
        }),
        detail: t('{{amount}} in total', {
          amount: formatQuota(overview.arrears.quota),
        }),
        link: { to: '/users' },
      })
    }
    return items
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
                    className='mb-1 block break-words whitespace-normal last:mb-0'
                  >
                    {topUp.currency
                      ? formatMinorMoney(
                          String(topUp.amount_minor),
                          topUp.currency,
                          topUp.exponent,
                          locale
                        )
                      : '—'}
                    <span className='text-muted-foreground block text-xs font-normal'>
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
      <div className='border-t'>
        {attention.length > 0 ? (
          <>
            <p className='flex items-center gap-2 px-4 pt-3 pb-1 text-xs font-medium'>
              {t('Needs attention')}
              <Badge variant='secondary'>{attention.length}</Badge>
            </p>
            <ul className='divide-y'>
              {attention.map((item) => (
                <AttentionRow key={item.key} item={item} />
              ))}
            </ul>
          </>
        ) : (
          <p className='text-muted-foreground flex items-center gap-2 px-4 py-3 text-sm'>
            <CircleCheck className='text-success size-4' aria-hidden />
            {data.billing_failed === null
              ? t('No open items. Billing status could not be read.')
              : t('Nothing needs attention right now')}
          </p>
        )}
      </div>
    </section>
  )
}
