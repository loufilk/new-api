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
import { Link } from '@tanstack/react-router'
import { Activity, ChevronRight, RefreshCw } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout/components/section-page-layout'
import { LoadingState } from '@/components/loading-state'
import { Button, buttonVariants } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { useMyKeyGroups } from '@/features/keys/hooks/use-my-key-groups'
import { getSuccessRateDotClass } from '@/features/performance-metrics/lib/format'
import { MarketGroupIcon } from '@/features/pricing/components/market-group-icon'
import {
  MARKET_PLATFORMS,
  type MarketPlatform,
} from '@/features/pricing/lib/market-groups'
import { toIntlLocale } from '@/i18n/languages'
import { cn } from '@/lib/utils'

import { GroupNoticeText } from './group-notice'
import { groupState, type GroupState } from './group-state'
import { GroupStateBadge } from './group-state-badge'
import {
  CHANNEL_STATUS_REFRESH_MS,
  useChannelStatus,
  type ChannelGroupHealth,
  type ChannelStatusGroup,
} from './use-channel-status'

const sorts = [
  ['ratio', 'Lowest multiplier'],
  ['success', 'Highest success rate'],
  ['ttft', 'Fastest first token'],
  ['status', 'Operational first'],
] as const
type Sort = (typeof sorts)[number][0]

type Verdict = 'healthy' | 'degraded' | 'broken' | 'unknown'

const verdicts: Array<{ value: Verdict; label: string; dot: string }> = [
  { value: 'healthy', label: 'Operational', dot: 'bg-success' },
  { value: 'degraded', label: 'Unstable', dot: 'bg-amber-500' },
  { value: 'broken', label: 'Not usable', dot: 'bg-destructive' },
  {
    value: 'unknown',
    label: 'Too few requests',
    dot: 'bg-muted-foreground/50',
  },
]

function verdictOf(state: GroupState): Verdict {
  return state === 'down' || state === 'offline' ? 'broken' : state
}

function sortGroups(groups: ChannelStatusGroup[], sort: Sort, locale?: string) {
  const missing = Number.POSITIVE_INFINITY
  const statusOrder = {
    healthy: 0,
    degraded: 1,
    unknown: 2,
    down: 3,
    offline: 4,
  }
  function rank({ ratio, health }: ChannelStatusGroup) {
    switch (sort) {
      case 'ratio':
        return ratio
      case 'success':
        return health.metrics_available && health.success_rate != null
          ? -health.success_rate
          : missing
      case 'ttft':
        return health.metrics_available
          ? (health.average_ttft_ms ?? missing)
          : missing
      case 'status':
        return statusOrder[groupState(health)]
    }
  }
  return [...groups].sort((a, b) => {
    const aRank = rank(a)
    const bRank = rank(b)
    return (
      (aRank === bRank ? 0 : aRank - bRank) ||
      a.label.localeCompare(b.label, locale) ||
      a.name.localeCompare(b.name, locale)
    )
  })
}

function useFormats() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const percent = new Intl.NumberFormat(locale, {
    style: 'percent',
    maximumFractionDigits: 2,
  })
  const milliseconds = new Intl.NumberFormat(locale, {
    style: 'unit',
    unit: 'millisecond',
    maximumFractionDigits: 2,
  })
  const timestamp = new Intl.DateTimeFormat(locale, {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
    timeZoneName: 'short',
  })
  const multiplier = new Intl.NumberFormat(locale, { maximumFractionDigits: 4 })
  return {
    locale,
    rate: (value: number | null) =>
      value == null ? t('No data') : percent.format(value / 100),
    latency: (value: number | null) =>
      value == null ? t('No data') : milliseconds.format(value),
    time: (value: number) => timestamp.format(value * 1000),
    ratio: (value: number) => `${multiplier.format(value)}×`,
  }
}

function RefreshCountdown({ from }: { from: number }) {
  const { t } = useTranslation()
  const [now, setNow] = useState(Date.now)
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [])
  const seconds = Math.max(
    0,
    Math.ceil((from + CHANNEL_STATUS_REFRESH_MS - now) / 1000)
  )
  return (
    <span
      className='text-muted-foreground text-xs tabular-nums'
      aria-hidden='true'
    >
      {t('Refresh in {{seconds}}s', { seconds })}
    </span>
  )
}

function HistoryBar({ health }: { health: ChannelGroupHealth }) {
  const { t } = useTranslation()
  const format = useFormats()
  return (
    <div className='min-w-0'>
      <div className='flex gap-[3px]' aria-hidden='true'>
        {health.buckets.map((bucket) => {
          const rate = health.metrics_available ? bucket.success_rate : null
          return (
            <span
              key={bucket.bucket_start}
              title={`${format.time(bucket.bucket_start)} · ${format.rate(rate)}`}
              className={cn(
                'h-6 min-w-0 flex-1 rounded-[3px]',
                rate == null
                  ? 'bg-foreground/[0.07]'
                  : getSuccessRateDotClass(rate)
              )}
            />
          )
        })}
      </div>
      <div className='text-muted-foreground mt-1 flex justify-between text-[0.6875rem]'>
        <span>{t('24 hours ago')}</span>
        <span>{t('Now')}</span>
      </div>
    </div>
  )
}

function HistoryTable({ health }: { health: ChannelGroupHealth }) {
  const { t } = useTranslation()
  const format = useFormats()
  if (!health.metrics_available) {
    return (
      <p className='text-muted-foreground py-3 text-sm'>
        {t('Group health metrics are unavailable.')}
      </p>
    )
  }
  return (
    <div className='overflow-hidden rounded-xl border'>
      <Table className='table-fixed [&_td]:whitespace-normal max-sm:[&_td]:text-xs [&_th]:whitespace-normal max-sm:[&_th]:text-xs'>
        <caption className='sr-only'>{t('Hourly history')}</caption>
        <TableHeader>
          <TableRow>
            <TableHead>{t('Time')}</TableHead>
            <TableHead>{t('Success rate')}</TableHead>
            <TableHead>{t('Avg. first-token latency')}</TableHead>
            <TableHead>{t('Cache hit rate')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody className='tabular-nums [&>tr]:h-auto'>
          {[...health.buckets].reverse().map((bucket) => (
            <TableRow key={bucket.bucket_start}>
              <TableCell>{format.time(bucket.bucket_start)}</TableCell>
              <TableCell>{format.rate(bucket.success_rate)}</TableCell>
              <TableCell>{format.latency(bucket.average_ttft_ms)}</TableCell>
              <TableCell>
                {format.rate(bucket.cache_hit_rate ?? null)}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  )
}

function GroupRow({
  group,
  suggested,
}: {
  group: ChannelStatusGroup
  suggested?: ChannelStatusGroup
}) {
  const { t } = useTranslation()
  const format = useFormats()
  const { health } = group
  const state = groupState(health)
  const usable = state !== 'offline' && state !== 'down'
  return (
    <Dialog>
      <li className='grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-5 gap-y-3 px-4 py-4 sm:px-5 lg:grid-cols-[minmax(0,1.5fr)_minmax(9rem,1.1fr)_7rem_12rem]'>
        <div className='flex min-w-0 items-center gap-3.5'>
          <span
            aria-hidden='true'
            className='bg-muted flex size-10 shrink-0 items-center justify-center rounded-xl'
          >
            <MarketGroupIcon
              meta={group.catalog}
              platform={group.platform}
              size={20}
            />
          </span>
          <div className='min-w-0'>
            <h3 className='truncate text-[0.9375rem] leading-snug font-semibold tracking-[-0.01em]'>
              {group.label}
            </h3>
            <p className='text-muted-foreground mt-0.5 truncate text-sm'>
              <span className='tabular-nums'>{format.ratio(group.ratio)}</span>
              {group.description && ` · ${t(group.description)}`}
            </p>
          </div>
        </div>
        <GroupStateBadge
          state={state}
          className='justify-self-end lg:order-3 lg:justify-self-start'
        />
        {health.notice && (
          <div className='col-span-full flex flex-wrap items-center gap-x-4 gap-y-1 lg:order-5 lg:ps-[3.375rem]'>
            <GroupNoticeText notice={health.notice} />
            {suggested && (
              <Link
                to='/keys'
                search={{ create: true, group: suggested.name }}
                className='text-primary text-sm font-medium hover:underline'
              >
                {t('Use {{group}} instead', { group: suggested.label })}
              </Link>
            )}
          </div>
        )}
        <div className='col-span-full lg:order-2 lg:col-span-1'>
          <HistoryBar health={health} />
        </div>
        <div className='col-span-full flex items-center justify-between gap-3 lg:order-4 lg:col-span-1 lg:justify-end'>
          <dl className='text-sm lg:me-auto'>
            <div className='flex gap-1.5'>
              <dt className='text-muted-foreground lg:sr-only'>
                {t('Success rate')}
              </dt>
              <dd className='font-medium tabular-nums'>
                {format.rate(
                  health.metrics_available ? health.success_rate : null
                )}
              </dd>
            </div>
          </dl>
          <div className='flex items-center gap-1'>
            {usable && (
              <Link
                to='/keys'
                search={{ create: true, group: group.name }}
                className={cn(
                  buttonVariants({ variant: 'outline', size: 'sm' }),
                  'rounded-full'
                )}
                aria-label={t('Create API key for {{name}}', {
                  name: group.label,
                })}
              >
                {t('Create key')}
              </Link>
            )}
            <DialogTrigger
              render={
                <Button
                  variant='ghost'
                  size='icon-sm'
                  className='text-muted-foreground rounded-full'
                />
              }
              aria-label={t('Details for {{name}}', { name: group.label })}
            >
              <ChevronRight aria-hidden='true' />
            </DialogTrigger>
          </div>
        </div>
      </li>
      <DialogContent className='sm:max-w-xl'>
        <DialogHeader>
          <DialogTitle className='pr-8'>{group.label}</DialogTitle>
          <DialogDescription>
            {group.description ? t(group.description) : t('Hourly history')}
          </DialogDescription>
        </DialogHeader>
        <dl className='grid grid-cols-3 gap-4'>
          <div>
            <dt className='text-muted-foreground text-xs'>{t('Now')}</dt>
            <dd className='mt-1.5'>
              <GroupStateBadge state={state} />
            </dd>
          </div>
          <div>
            <dt className='text-muted-foreground text-xs'>
              {t('24h success rate')}
            </dt>
            <dd className='mt-1 text-lg font-semibold tabular-nums'>
              {format.rate(
                health.metrics_available ? health.success_rate : null
              )}
            </dd>
          </div>
          <div>
            <dt className='text-muted-foreground text-xs'>
              {t('Avg. first-token latency')}
            </dt>
            <dd className='mt-1 text-lg font-semibold tabular-nums'>
              {format.latency(
                health.metrics_available ? health.average_ttft_ms : null
              )}
            </dd>
          </div>
        </dl>
        {health.metrics_available && health.cache_hit_rate != null && (
          <p className='text-muted-foreground text-sm'>
            {t('Cache hit rate')}{' '}
            <span className='text-foreground font-medium tabular-nums'>
              {format.rate(health.cache_hit_rate)}
            </span>
          </p>
        )}
        <HistoryBar health={health} />
        <HistoryTable health={health} />
      </DialogContent>
    </Dialog>
  )
}

function GroupSection(props: {
  title: string
  description?: string
  groups: ChannelStatusGroup[]
  /** Every group the customer may pick, for "use this one instead". */
  all: ChannelStatusGroup[]
}) {
  if (props.groups.length === 0) return null
  return (
    <section className='space-y-2.5'>
      <div className='flex flex-wrap items-baseline gap-x-2.5 px-1'>
        <h2 className='text-base font-semibold tracking-[-0.01em]'>
          {props.title}
        </h2>
        {props.description && (
          <p className='text-muted-foreground text-sm'>{props.description}</p>
        )}
      </div>
      <ul className='bg-card shadow-surface divide-border/70 divide-y rounded-2xl'>
        {props.groups.map((group) => (
          <GroupRow
            key={group.name}
            group={group}
            suggested={props.all.find(
              (item) =>
                item.name !== group.name &&
                item.name === group.health.notice?.suggest_group
            )}
          />
        ))}
      </ul>
    </section>
  )
}

function headline(mine: ChannelStatusGroup[], all: ChannelStatusGroup[]) {
  const scope = mine.length > 0 ? mine : all
  const troubled = scope.filter((group) => {
    const verdict = verdictOf(groupState(group.health))
    return verdict === 'broken' || verdict === 'degraded'
  }).length
  if (mine.length > 0) {
    return troubled === 0
      ? { key: 'Every group your keys use is working.', count: 0 }
      : {
          key: '{{count}} of the groups your keys use need attention.',
          count: troubled,
        }
  }
  return troubled === 0
    ? { key: 'All groups are working.', count: 0 }
    : { key: '{{count}} groups need attention.', count: troubled }
}

export function ChannelStatusPage() {
  const { t } = useTranslation()
  const { locale } = useFormats()
  const [autoRefresh, setAutoRefresh] = useState(true)
  const [platform, setPlatform] = useState<MarketPlatform | 'all'>('all')
  const [verdict, setVerdict] = useState<Verdict | 'all'>('all')
  const [sort, setSort] = useState<Sort>('ratio')
  const query = useChannelStatus(autoRefresh)
  const myGroups = useMyKeyGroups()
  const groups = query.isError ? [] : (query.data?.groups ?? [])
  const isMine = (group: ChannelStatusGroup) =>
    myGroups.groups.includes(group.name)
  const shown = sortGroups(
    groups.filter(
      (group) =>
        (platform === 'all' || group.platform === platform) &&
        (verdict === 'all' || verdictOf(groupState(group.health)) === verdict)
    ),
    sort,
    locale
  )
  const mine = shown.filter(isMine)
  const others = shown.filter((group) => !isMine(group))
  const summary = headline(groups.filter(isMine), groups)
  const refresh = () => {
    void query.refetch()
  }
  return (
    <SectionPageLayout stackActionsOnMobile>
      <SectionPageLayout.Title>{t('Channel status')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        {autoRefresh &&
          !query.isFetching &&
          !query.isError &&
          query.dataUpdatedAt > 0 && (
            <RefreshCountdown
              key={query.dataUpdatedAt}
              from={query.dataUpdatedAt}
            />
          )}
        <Button
          variant={autoRefresh ? 'secondary' : 'outline'}
          aria-pressed={autoRefresh}
          onClick={() => setAutoRefresh((value) => !value)}
        >
          {t('Auto-refresh')}
        </Button>
        <Button variant='outline' onClick={refresh} disabled={query.isFetching}>
          <RefreshCw
            aria-hidden='true'
            className={query.isFetching ? 'animate-spin' : undefined}
          />
          {t('Refresh')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='mx-auto w-full max-w-6xl space-y-6'>
          {query.isPending && <LoadingState />}
          {query.isError && (
            <ErrorState
              title={t('Could not load channel status')}
              onRetry={refresh}
            />
          )}
          {query.isSuccess && (
            <>
              <section className='space-y-4'>
                <div className='space-y-1'>
                  {groups.length > 0 && (
                    <p className='text-lg leading-snug font-medium tracking-[-0.01em]'>
                      {t(summary.key, { count: summary.count })}
                    </p>
                  )}
                  <p className='text-muted-foreground text-sm'>
                    {t(
                      'Status looks at the last few hours. The bars show the last 24 hours, one per hour.'
                    )}
                  </p>
                  {query.data?.incomplete && (
                    <p role='status' className='text-muted-foreground text-sm'>
                      {t('Some health results are unavailable.')}
                    </p>
                  )}
                </div>
                <div
                  role='group'
                  aria-label={t('Status')}
                  className='grid grid-cols-2 gap-2.5 sm:grid-cols-4'
                >
                  {verdicts.map((item) => {
                    const count = groups.filter(
                      (group) =>
                        verdictOf(groupState(group.health)) === item.value
                    ).length
                    const active = verdict === item.value
                    return (
                      <button
                        key={item.value}
                        type='button'
                        aria-pressed={active}
                        onClick={() => setVerdict(active ? 'all' : item.value)}
                        className={cn(
                          'bg-card shadow-surface focus-visible:ring-ring/50 rounded-2xl px-4 py-3 text-start transition-shadow outline-none focus-visible:ring-3',
                          active && 'ring-foreground/70 ring-2'
                        )}
                      >
                        <span className='text-muted-foreground flex items-center gap-1.5 text-sm'>
                          <span
                            aria-hidden
                            className={cn('size-2 rounded-full', item.dot)}
                          />
                          {t(item.label)}
                        </span>
                        <span className='mt-0.5 block text-2xl font-semibold tracking-[-0.02em] tabular-nums'>
                          {count}
                        </span>
                      </button>
                    )
                  })}
                </div>
              </section>
              <div className='flex flex-wrap items-center justify-between gap-2'>
                <div
                  className='flex flex-wrap gap-1.5'
                  role='group'
                  aria-label={t('Platform')}
                >
                  <PlatformButton
                    active={platform === 'all'}
                    onClick={() => setPlatform('all')}
                  >
                    {t('All')} ({groups.length})
                  </PlatformButton>
                  {Object.entries(MARKET_PLATFORMS).map(([key, label]) => {
                    const value = key as MarketPlatform
                    const count = groups.filter(
                      (group) => group.platform === value
                    ).length
                    // Keep the selected platform operable even if it becomes empty.
                    return count || platform === value ? (
                      <PlatformButton
                        key={value}
                        active={platform === value}
                        onClick={() => setPlatform(value)}
                      >
                        <span aria-hidden='true' className='inline-flex'>
                          <MarketGroupIcon platform={value} size={13} />
                        </span>
                        {t(label)} ({count})
                      </PlatformButton>
                    ) : null
                  })}
                </div>
                <NativeSelect
                  size='sm'
                  aria-label={t('Sort groups')}
                  value={sort}
                  onChange={(event) => setSort(event.target.value as Sort)}
                >
                  {sorts.map(([value, label]) => (
                    <NativeSelectOption key={value} value={value}>
                      {t(label)}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </div>
              {shown.length ? (
                <div className='space-y-7'>
                  <GroupSection
                    title={t('Groups I use')}
                    groups={mine}
                    all={query.data.groups}
                  />
                  <GroupSection
                    title={
                      mine.length > 0 ? t('Other groups') : t('All groups')
                    }
                    groups={others}
                    all={query.data.groups}
                  />
                </div>
              ) : (
                <EmptyState
                  icon={Activity}
                  title={t('No groups to show')}
                  bordered
                />
              )}
            </>
          )}
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}

function PlatformButton(props: {
  active: boolean
  onClick: () => void
  children: ReactNode
}) {
  return (
    <Button
      variant='ghost'
      size='sm'
      aria-pressed={props.active}
      onClick={props.onClick}
      className={cn(
        'h-8 rounded-full px-3 text-sm font-normal',
        props.active
          ? 'bg-foreground text-background hover:bg-foreground/90 hover:text-background font-medium'
          : 'bg-foreground/[0.045] hover:bg-foreground/[0.08] dark:bg-foreground/[0.07]'
      )}
    >
      {props.children}
    </Button>
  )
}
