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
import {
  useQueries,
  useQuery,
  useQueryClient,
  type UseQueryResult,
} from '@tanstack/react-query'
import { Link, type LinkProps } from '@tanstack/react-router'
import {
  ChevronDown,
  ChevronRight,
  CircleAlert,
  CircleCheck,
} from 'lucide-react'
import { lazy, Suspense, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button, buttonVariants } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Skeleton } from '@/components/ui/skeleton'
import {
  extensionConsoleTools,
  type OpenWorkEntry,
  type OpenWorkSource,
} from '@/extensions'
import { getChannels } from '@/features/channels/api'
import { CHANNEL_STATUS } from '@/features/channels/constants'
import { handleEnableChannel, handleTestChannel } from '@/features/channels/lib'
import {
  CHANNEL_PROBLEM_LABEL,
  channelDisabledReason,
  channelProblem,
} from '@/features/channels/lib/channel-problem'
import type { AdminOverview } from '@/features/dashboard/types'
import { listSupportTickets } from '@/features/support/api'
import { WITHDRAWAL_TICKET_TAG } from '@/features/support/lib/ticket-draft'
import type { SupportTicket } from '@/features/support/types'
import { getUsers } from '@/features/users/api'
import { toIntlLocale } from '@/i18n/languages'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import { formatQuota, formatTimestamp } from '@/lib/format'
import { ROLE } from '@/lib/roles'
import { requireServerSuccess } from '@/lib/server-error-message'
import type { AuthUser } from '@/stores/auth-store'

const RecordWithdrawalForm = lazy(async () => ({
  default: (
    await import('@/features/agent-platform/components/record-withdrawal-form')
  ).RecordWithdrawalForm,
}))

/** How many entries a row shows before it points to the complete list. */
const ENTRY_LIMIT = 5

const readOptions = {
  retry: false,
  staleTime: 30_000,
  meta: { errorToast: false, redirectOnInternalServerError: false },
} as const
const countOptions = { ...readOptions, refetchInterval: 60_000 } as const

type PageLink = Pick<LinkProps, 'to' | 'params' | 'search'>

function OpenWorkRow(props: {
  label: string
  detail?: string
  link?: PageLink
  /** The entries, shown when the row is opened. */
  children?: ReactNode
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const label = (
    <>
      <CircleAlert className='text-warning size-4 shrink-0' aria-hidden />
      <span className='min-w-0 flex-1 text-start text-sm'>
        {props.label}
        {props.detail && (
          <span className='text-muted-foreground ms-2 text-xs tabular-nums'>
            {props.detail}
          </span>
        )}
      </span>
    </>
  )
  const className = 'flex min-h-11 items-center gap-2.5 px-4 py-2'
  const interactive =
    'hover:bg-muted/50 focus-visible:ring-ring outline-none focus-visible:ring-2 focus-visible:ring-inset'
  if (props.children) {
    return (
      <li>
        <Collapsible open={open} onOpenChange={setOpen}>
          <div className='flex items-stretch'>
            <CollapsibleTrigger
              className={`${className} ${interactive} min-w-0 flex-1 cursor-pointer`}
            >
              {label}
              <ChevronDown
                className={`text-muted-foreground size-4 shrink-0 transition-transform ${open ? 'rotate-180' : ''}`}
                aria-hidden
              />
            </CollapsibleTrigger>
            {props.link && (
              <Link
                {...props.link}
                className={`${interactive} text-muted-foreground hover:text-foreground flex shrink-0 items-center border-s px-4 text-xs`}
              >
                {t('View all')}
              </Link>
            )}
          </div>
          <CollapsibleContent>{props.children}</CollapsibleContent>
        </Collapsible>
      </li>
    )
  }
  if (!props.link) return <li className={className}>{label}</li>
  return (
    <li>
      <Link {...props.link} className={`${className} ${interactive}`}>
        {label}
        <ChevronRight
          className='text-muted-foreground size-4 shrink-0'
          aria-hidden
        />
      </Link>
    </li>
  )
}

function EntryList(props: {
  entries: OpenWorkEntry[]
  children: (entry: OpenWorkEntry) => ReactNode
}) {
  const { t } = useTranslation()
  if (props.entries.length === 0) {
    return (
      <p className='text-muted-foreground px-4 pb-3 text-sm'>
        {t('Nothing is waiting here any more.')}
      </p>
    )
  }
  return (
    <ul className='bg-muted/30 divide-y border-t'>
      {props.entries.slice(0, ENTRY_LIMIT).map((entry) => (
        <li
          key={entry.id}
          className='flex flex-wrap items-center gap-x-3 gap-y-1 py-2 ps-10 pe-4'
        >
          <span className='min-w-0 flex-1 basis-48'>
            <span className='block truncate text-sm'>{entry.title}</span>
            <span className='text-muted-foreground block truncate text-xs tabular-nums'>
              {entry.detail}
            </span>
          </span>
          <span className='flex shrink-0 items-center gap-1'>
            {props.children(entry)}
          </span>
        </li>
      ))}
    </ul>
  )
}

/** Entries that are only read when their row is opened. */
function LoadedEntries(props: {
  query: UseQueryResult<OpenWorkEntry[]>
  children: (entry: OpenWorkEntry) => ReactNode
}) {
  const { data, isError, isFetching, refetch } = props.query
  if (isError) {
    return <LoadFailed pending={isFetching} onRetry={() => void refetch()} />
  }
  return data ? (
    <EntryList entries={data}>{props.children}</EntryList>
  ) : (
    <Skeleton className='mx-4 mb-3 h-16' />
  )
}

function LoadFailed(props: { pending: boolean; onRetry: () => void }) {
  const { t } = useTranslation()
  return (
    <p
      role='status'
      className='text-muted-foreground flex flex-wrap items-center gap-2 px-4 py-2 text-sm'
    >
      {t('Some open work could not be loaded.')}
      <Button
        size='sm'
        variant='outline'
        disabled={props.pending}
        onClick={props.onRetry}
      >
        {t('Retry')}
      </Button>
    </p>
  )
}

/** The names of the actions repeat, so they also say what they belong to. */
function EntryLink(props: { link: PageLink; entry: string; children: string }) {
  return (
    <Link
      {...props.link}
      className={buttonVariants({ size: 'sm', variant: 'outline' })}
      aria-label={`${props.children}: ${props.entry}`}
    >
      {props.children}
    </Link>
  )
}

function DisabledChannels(props: { user: AuthUser }) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [busy, setBusy] = useState(false)
  const query = useQuery({
    ...readOptions,
    queryKey: ['dashboard', 'open-work', props.user.id, 'channels'],
    queryFn: async () => {
      const response = requireServerSuccess(
        await getChannels({ status: 'disabled', page_size: 100 })
      )
      return (response.data?.items ?? [])
        .filter((channel) => channel.status === CHANNEL_STATUS.AUTO_DISABLED)
        .map((channel) => {
          const problem = channelProblem(channel)
          return {
            id: channel.id,
            title: `#${channel.id} · ${channel.name}`,
            detail: problem
              ? t(CHANNEL_PROBLEM_LABEL[problem])
              : channelDisabledReason(channel),
          }
        })
    },
  })
  const mayOperate = hasPermission(
    props.user,
    ADMIN_PERMISSION_RESOURCES.CHANNEL,
    ADMIN_PERMISSION_ACTIONS.OPERATE
  )
  const run = async (action: () => Promise<void>) => {
    setBusy(true)
    try {
      await action()
    } finally {
      setBusy(false)
    }
  }
  return (
    <LoadedEntries query={query}>
      {(entry) =>
        mayOperate && (
          <>
            <Button
              size='sm'
              variant='outline'
              disabled={busy}
              aria-label={`${t('Test')}: ${entry.title}`}
              onClick={() =>
                void run(() =>
                  handleTestChannel(entry.id, { channelName: entry.title })
                )
              }
            >
              {t('Test')}
            </Button>
            <Button
              size='sm'
              variant='outline'
              disabled={busy}
              aria-label={`${t('Enable')}: ${entry.title}`}
              onClick={() =>
                void run(() =>
                  handleEnableChannel(entry.id, client, () => {
                    void client.invalidateQueries({ queryKey: ['dashboard'] })
                  })
                )
              }
            >
              {t('Enable')}
            </Button>
          </>
        )
      }
    </LoadedEntries>
  )
}

const ticketEntry = (ticket: SupportTicket): OpenWorkEntry => ({
  id: ticket.id,
  title: `#${ticket.id} · ${ticket.subject.replace(WITHDRAWAL_TICKET_TAG, '').trim()}`,
  detail: formatTimestamp(ticket.last_message_at),
})

function UnreadTickets(props: { user: AuthUser }) {
  const { t } = useTranslation()
  const query = useQuery({
    ...readOptions,
    // Starts like the lists of the support page, which refreshes them.
    queryKey: ['support-tickets', props.user.id, true, 'open-work', 'unread'],
    queryFn: async ({ signal }) => {
      const page = await listSupportTickets({
        admin: true,
        unreadOnly: true,
        pageSize: ENTRY_LIMIT,
        signal,
      })
      return page.items.map(ticketEntry)
    },
  })
  return (
    <LoadedEntries query={query}>
      {(entry) => (
        <EntryLink
          link={{ to: '/support', search: { ticket: entry.id } }}
          entry={entry.title}
        >
          {t('Reply')}
        </EntryLink>
      )}
    </LoadedEntries>
  )
}

function WithdrawalRequests(props: {
  user: AuthUser
  tickets: SupportTicket[]
}) {
  const { t } = useTranslation()
  const [recording, setRecording] = useState<SupportTicket | null>(null)
  return (
    <>
      <EntryList entries={props.tickets.map(ticketEntry)}>
        {(entry) => (
          <>
            {props.user.role === ROLE.SUPER_ADMIN && (
              <Button
                size='sm'
                variant='outline'
                aria-label={`${t('Record withdrawal')}: ${entry.title}`}
                onClick={() =>
                  setRecording(
                    props.tickets.find((ticket) => ticket.id === entry.id) ??
                      null
                  )
                }
              >
                {t('Record withdrawal')}
              </Button>
            )}
            <EntryLink
              link={{ to: '/support', search: { ticket: entry.id } }}
              entry={entry.title}
            >
              {t('Reply')}
            </EntryLink>
          </>
        )}
      </EntryList>
      {recording && (
        <Suspense>
          <RecordWithdrawalForm
            userId={recording.user_id}
            evidence={t('Ticket #{{id}}', { id: recording.id })}
            onClose={() => setRecording(null)}
          />
        </Suspense>
      )}
    </>
  )
}

function NegativeBalances(props: { user: AuthUser }) {
  const { t } = useTranslation()
  const query = useQuery({
    ...readOptions,
    queryKey: ['dashboard', 'open-work', props.user.id, 'balances'],
    queryFn: async () => {
      const response = requireServerSuccess(
        await getUsers({
          sort_by: 'quota',
          sort_order: 'asc',
          page_size: ENTRY_LIMIT,
        })
      )
      return (response.data?.items ?? [])
        .filter((user) => user.quota < 0)
        .map((user) => ({
          id: user.id,
          title: `#${user.id} · ${user.username}`,
          detail: formatQuota(user.quota),
        }))
    },
  })
  return (
    <LoadedEntries query={query}>
      {(entry) => (
        <EntryLink
          link={{ to: '/users', search: { filter: String(entry.id) } }}
          entry={entry.title}
        >
          {t('Review')}
        </EntryLink>
      )}
    </LoadedEntries>
  )
}

function Applications(props: {
  source: OpenWorkSource
  entries: OpenWorkEntry[]
}) {
  const { t } = useTranslation()
  const [selected, setSelected] = useState<number | null>(null)
  const { Review } = props.source
  return (
    <>
      <EntryList entries={props.entries}>
        {(entry) => (
          <Button
            size='sm'
            variant='outline'
            aria-label={`${t('Review')}: ${entry.title}`}
            onClick={() => setSelected(entry.id)}
          >
            {t('Review')}
          </Button>
        )}
      </EntryList>
      {selected !== null && (
        <Review
          key={selected}
          id={selected}
          onClose={() => setSelected(null)}
        />
      )}
    </>
  )
}

/** What waits for an administrator, with the first entries of each kind. */
export function OpenWork(props: { overview: AdminOverview; user: AuthUser }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { overview, user } = props
  const isRoot = user.role === ROLE.SUPER_ADMIN

  const withdrawals = useQuery({
    ...countOptions,
    queryKey: ['support-tickets', user.id, true, 'open-work', 'withdrawals'],
    // Opening a request marks it as read, but it stays open until answered.
    queryFn: ({ signal }) =>
      listSupportTickets({
        admin: true,
        keyword: WITHDRAWAL_TICKET_TAG,
        status: 'processing',
        pageSize: ENTRY_LIMIT,
        signal,
      }),
  })
  const extension = useQuery({
    ...readOptions,
    queryKey: ['open-work-sources'],
    queryFn: async () => ({
      sourcesFor: (await extensionConsoleTools().loadOpenWork()).default,
    }),
    staleTime: Number.POSITIVE_INFINITY,
  })
  const sources = extension.data?.sourcesFor(user) ?? []
  const applications = useQueries({
    queries: sources.map((source) => ({
      ...countOptions,
      gcTime: 0,
      queryKey: [...source.queryKey, locale],
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        source.load(signal, locale),
    })),
  })

  const reads = [withdrawals, extension, ...applications]
  const failed = reads.filter((read) => read.isError && !read.data)
  const loading = reads.some((read) => read.isPending)

  const rows: ReactNode[] = []
  if (overview.billing_failed) {
    rows.push(
      <OpenWorkRow
        key='billing'
        label={t('{{count}} charges failed and are waiting for replay', {
          count: overview.billing_failed,
        })}
        link={
          isRoot
            ? { to: '/system-info', search: { tab: 'speed-billing' } }
            : undefined
        }
      />
    )
  }
  if (overview.channels.auto_disabled > 0) {
    rows.push(
      <OpenWorkRow
        key='channels'
        label={t('{{count}} channels were disabled automatically', {
          count: overview.channels.auto_disabled,
        })}
        link={{ to: '/channels', search: { status: ['disabled'] } }}
      >
        <DisabledChannels user={user} />
      </OpenWorkRow>
    )
  }
  if (overview.tickets_awaiting_reply > 0) {
    rows.push(
      <OpenWorkRow
        key='tickets'
        label={t('{{count}} support tickets are waiting for a reply', {
          count: overview.tickets_awaiting_reply,
        })}
        link={{ to: '/support' }}
      >
        <UnreadTickets user={user} />
      </OpenWorkRow>
    )
  }
  if (withdrawals.data && withdrawals.data.total > 0) {
    rows.push(
      <OpenWorkRow
        key='withdrawals'
        label={t('{{count}} withdrawal requests are waiting', {
          count: withdrawals.data.total,
        })}
        link={{ to: '/support' }}
      >
        <WithdrawalRequests user={user} tickets={withdrawals.data.items} />
      </OpenWorkRow>
    )
  }
  for (const [index, source] of sources.entries()) {
    const waiting = applications[index]?.data
    if (!waiting?.total) continue
    rows.push(
      <OpenWorkRow
        key={source.key}
        label={t(source.label, { count: waiting.total })}
        link={{ to: source.page }}
      >
        <Applications source={source} entries={waiting.entries} />
      </OpenWorkRow>
    )
  }
  if (overview.arrears.users > 0) {
    rows.push(
      <OpenWorkRow
        key='arrears'
        label={t('{{count}} accounts have a negative balance', {
          count: overview.arrears.users,
        })}
        detail={t('{{amount}} in total', {
          amount: formatQuota(overview.arrears.quota),
        })}
        link={{ to: '/users' }}
      >
        <NegativeBalances user={user} />
      </OpenWorkRow>
    )
  }

  return (
    <div className='border-t'>
      {rows.length > 0 && (
        <>
          <p className='flex items-center gap-2 px-4 pt-3 pb-1 text-xs font-medium'>
            {t('Needs attention')}
            <Badge variant='secondary'>{rows.length}</Badge>
          </p>
          <ul className='divide-y'>{rows}</ul>
        </>
      )}
      {rows.length === 0 && loading && <Skeleton className='m-3 h-6' />}
      {rows.length === 0 && !loading && failed.length === 0 && (
        <p className='text-muted-foreground flex items-center gap-2 px-4 py-3 text-sm'>
          <CircleCheck className='text-success size-4' aria-hidden />
          {overview.billing_failed === null
            ? t('No open items. Billing status could not be read.')
            : t('Nothing needs attention right now')}
        </p>
      )}
      {failed.length > 0 && (
        <LoadFailed
          pending={failed.some((read) => read.isFetching)}
          onRetry={() => {
            for (const read of failed) void read.refetch()
          }}
        />
      )}
    </div>
  )
}
