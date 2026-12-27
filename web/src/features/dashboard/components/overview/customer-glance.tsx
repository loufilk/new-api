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
import { ChevronRight } from 'lucide-react'
import { useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { GroupNoticeText } from '@/features/channel-status/group-notice'
import {
  GROUP_STATE_META,
  groupState,
} from '@/features/channel-status/group-state'
import { useGroupStatuses } from '@/features/channel-status/use-channel-status'
import { useMyKeyGroups } from '@/features/keys/hooks/use-my-key-groups'
import { formatNumber, formatQuota } from '@/lib/format'
import { requireServerSuccess } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import { getUserQuotaDates } from '../../api'
import { loadTodayStats, reconcileSpending } from './today-stats'

const HOUR = 3600
const DAY = 24 * HOUR
const MAX_GROUPS = 5

function dayBounds() {
  const now = Math.floor(Date.now() / 1000)
  const midnight = new Date()
  midnight.setHours(0, 0, 0, 0)
  return { now, midnight: Math.floor(midnight.getTime() / 1000) }
}

function useSpending() {
  const session = useAuthStore((state) => state.auth.session?.sid)
  return useQuery({
    queryKey: ['dashboard', 'overview', 'spending', session],
    refetchInterval: 60_000,
    staleTime: 60_000,
    retry: false,
    meta: { errorToast: false, redirectOnInternalServerError: false },
    queryFn: async () => {
      const range = dayBounds()
      const response = requireServerSuccess(
        await getUserQuotaDates({
          start_timestamp: range.now - DAY,
          end_timestamp: range.now + HOUR,
          default_time: 'hour',
        })
      )
      const firstHour = Math.floor((range.now - DAY) / HOUR) * HOUR + HOUR
      const hours = Array.from({ length: 24 }, () => 0)
      let today = 0
      let requestsToday = 0
      let lastDay = 0
      for (const item of response.data ?? []) {
        const time = Number(item.created_at) || 0
        const quota = Number(item.quota) || 0
        lastDay += quota
        if (time >= range.midnight) {
          today += quota
          requestsToday += Number(item.count) || 0
        }
        const index = Math.floor((time - firstHour) / HOUR)
        if (index >= 0 && index < hours.length) hours[index] += quota
      }
      return { hours, today, requestsToday, lastDay }
    },
  })
}

function useTodayStats() {
  const session = useAuthStore((state) => state.auth.session?.sid)
  return useQuery({
    queryKey: ['dashboard', 'overview', 'today', session],
    staleTime: 60_000,
    refetchInterval: 60_000,
    retry: false,
    meta: { errorToast: false, redirectOnInternalServerError: false },
    queryFn: () => loadTodayStats(dayBounds()),
  })
}

function Tile(props: {
  label: string
  children: ReactNode
  footer: ReactNode
  className?: string
}) {
  return (
    <div
      className={cn(
        'bg-card shadow-surface flex min-w-0 flex-col rounded-3xl p-4 sm:p-5',
        props.className
      )}
    >
      <p className='text-muted-foreground text-sm'>{props.label}</p>
      <div className='mt-1.5 min-w-0 flex-1'>{props.children}</div>
      <div className='text-muted-foreground mt-4 text-sm'>{props.footer}</div>
    </div>
  )
}

function BigNumber(props: { children: ReactNode; className?: string }) {
  return (
    <p
      className={cn(
        'truncate text-[1.75rem] leading-tight font-semibold tracking-[-0.03em] tabular-nums sm:text-[2rem]',
        props.className
      )}
    >
      {props.children}
    </p>
  )
}

function BalanceTile(props: { lastDay: number | undefined }) {
  const { t } = useTranslation()
  const balance = Number(useAuthStore((state) => state.auth.user?.quota ?? 0))
  const days = props.lastDay ? balance / props.lastDay : null
  let note = t('No spending in the last 24 hours')
  if (balance <= 0) {
    note = t('Add credit before your next request.')
  } else if (days != null && days < 1) {
    note = t('Less than a day left at this pace')
  } else if (days != null) {
    note = t('About {{count}} days left at this pace', {
      count: Math.min(999, Math.floor(days)),
    })
  }
  const low = balance <= 0 || (days != null && days < 3)
  return (
    <Tile
      label={t('Balance')}
      className='col-span-2 lg:col-span-1'
      footer={
        <span className='flex items-center justify-between gap-3'>
          <span className={cn('min-w-0', low && 'text-destructive')}>
            {props.lastDay == null && balance > 0 ? '\u00a0' : note}
          </span>
          <Button
            size='sm'
            className='rounded-full px-3.5'
            variant={low ? 'default' : 'secondary'}
            render={<Link to='/wallet' />}
          >
            {t('Top up')}
          </Button>
        </span>
      }
    >
      <BigNumber>{formatQuota(balance)}</BigNumber>
    </Tile>
  )
}

function SpendingTile(props: {
  usage: ReturnType<typeof reconcileSpending>
  failed: boolean
}) {
  const { t } = useTranslation()
  const { today, requests, hours } = props.usage
  const peak = Math.max(1, ...(hours ?? []))
  return (
    <Tile
      label={t('Spent today')}
      footer={
        requests != null
          ? t('{{count}} requests', { count: requests })
          : '\u00a0'
      }
    >
      {today != null ? (
        <>
          <BigNumber>{formatQuota(today)}</BigNumber>
          {hours && (
            <div
              role='img'
              aria-label={t('Spending per hour, last 24 hours')}
              className='mt-3 flex h-8 items-end gap-[2px]'
            >
              {hours.map((quota, index) => (
                <span
                  // Fixed hourly slots; the position is the identity.
                  // eslint-disable-next-line react/no-array-index-key
                  key={index}
                  className={cn(
                    'min-h-[2px] flex-1 rounded-[1.5px]',
                    quota > 0 ? 'bg-primary/70' : 'bg-foreground/10'
                  )}
                  style={{ height: `${(quota / peak) * 100}%` }}
                />
              ))}
            </div>
          )}
        </>
      ) : (
        <TileFallback failed={props.failed} />
      )}
    </Tile>
  )
}

function TileFallback(props: { failed: boolean }) {
  const { t } = useTranslation()
  if (props.failed) {
    return (
      <p className='text-muted-foreground pt-2 text-sm'>
        {t('Could not load this right now')}
      </p>
    )
  }
  return <Skeleton className='mt-1 h-8 w-28 rounded-lg' />
}

function FailuresTile({ query }: { query: ReturnType<typeof useTodayStats> }) {
  const { t } = useTranslation()
  const failures = query.data?.errors
  return (
    <Tile
      label={t('Failed today')}
      footer={
        failures ? (
          <Link
            to='/usage-logs/$section'
            params={{ section: 'common' }}
            search={{ type: ['5'] }}
            className='text-primary inline-flex items-center gap-0.5 font-medium hover:underline'
          >
            {t('See why')}
            <ChevronRight aria-hidden className='size-4' />
          </Link>
        ) : (
          t('Failed requests with their reasons are in Usage Logs.')
        )
      }
    >
      {failures == null ? (
        <TileFallback failed={query.isError} />
      ) : (
        <BigNumber className={failures > 0 ? 'text-destructive' : undefined}>
          {formatNumber(failures)}
        </BigNumber>
      )}
    </Tile>
  )
}

function GroupsTile() {
  const { t } = useTranslation()
  const mine = useMyKeyGroups()
  const names = useMemo(() => mine.groups.slice(0, MAX_GROUPS), [mine.groups])
  const query = useGroupStatuses(names)
  const groups = query.data?.groups ?? []
  const waiting = mine.isPending || (names.length > 0 && query.isPending)
  let body: ReactNode
  if (waiting) {
    body = <TileFallback failed={false} />
  } else if (mine.isError || query.isError) {
    body = <TileFallback failed />
  } else if (groups.length === 0) {
    body = (
      <p className='pt-1 text-sm leading-6'>
        {t('Create a key and the groups it uses show up here.')}
      </p>
    )
  } else {
    const ordered = names.flatMap((name) =>
      groups.filter((group) => group.name === name)
    )
    body = (
      <ul className='space-y-1.5 pt-1'>
        {ordered.map((group) => {
          const meta = GROUP_STATE_META[groupState(group.health)]
          return (
            <li key={group.name} className='text-sm'>
              <div className='flex items-center justify-between gap-3'>
                <span className='min-w-0 truncate font-medium'>
                  {group.label}
                </span>
                <span
                  className={cn(
                    'flex shrink-0 items-center gap-1.5',
                    meta.text
                  )}
                >
                  <span
                    aria-hidden
                    className={cn('size-2 rounded-full', meta.dot)}
                  />
                  {t(meta.label)}
                </span>
              </div>
              {group.health.notice && (
                <GroupNoticeText
                  notice={group.health.notice}
                  className='mt-0.5 text-xs'
                />
              )}
            </li>
          )
        })}
      </ul>
    )
  }
  return (
    <Tile
      label={t('Groups I use')}
      className='col-span-2 lg:col-span-1'
      footer={
        <Link
          to='/channel-status'
          className='text-primary inline-flex items-center gap-0.5 font-medium hover:underline'
        >
          {t('All groups')}
          <ChevronRight aria-hidden className='size-4' />
        </Link>
      }
    >
      {body}
    </Tile>
  )
}

/** What a customer opens the console for: money, failures, and "is it up?". */
export function CustomerGlance() {
  const { t } = useTranslation()
  const headingId = 'overview-glance'
  const spending = useSpending()
  const stats = useTodayStats()
  const showFailures = stats.data?.errors !== null
  const usage = reconcileSpending(spending.data, stats.data)
  return (
    <section aria-labelledby={headingId}>
      <h3 id={headingId} className='sr-only'>
        {t('Usage at a glance')}
      </h3>
      <div
        className={cn(
          'grid grid-cols-2 gap-3 sm:gap-4',
          showFailures
            ? 'lg:grid-cols-[1.15fr_1fr_0.85fr_1.3fr]'
            : 'lg:grid-cols-3 [&>:last-child]:col-span-2 lg:[&>:last-child]:col-span-1'
        )}
      >
        <BalanceTile lastDay={usage.lastDay} />
        <SpendingTile
          usage={usage}
          failed={spending.isError && stats.isError}
        />
        {showFailures && <FailuresTile query={stats} />}
        <GroupsTile />
      </div>
    </section>
  )
}
