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
import { Activity, CheckCircle2, Clock3, ListTodo } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { StatCard } from '@/features/dashboard/components/ui/stat-card'
import { toIntlLocale } from '@/i18n/languages'
import { formatBytes, formatNumber, formatTimestamp } from '@/lib/format'

import type { SpeedBillingStatus } from './api'

export function SpeedBillingMetrics(props: { status: SpeedBillingStatus }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const data = props.status
  const accounting = data.accounting
  const queue = data.queue
  const averageCommit =
    accounting.committed_batches > 0
      ? accounting.commit_duration_ns / accounting.committed_batches / 1_000_000
      : 0
  const counters = [
    [t('Enqueued events'), accounting.enqueued],
    [t('Applied events'), accounting.applied],
    [t('Deduplicated events'), accounting.duplicates],
    [t('Direct settlement fallbacks'), accounting.direct_fallbacks],
    [t('Settlement failures'), accounting.failures],
    [t('Lost billing events'), accounting.lost],
    [t('Moved to dead letters'), accounting.dead_letters],
    [t('Hold fail-open events'), accounting.hold_fail_open],
    [t('Hold release errors'), accounting.hold_release_errors],
    [t('Subscription period skips'), accounting.subscription_period_skips],
    [
      t('Unknown task delivery estimates'),
      data.tasks.unknown_delivery_estimates,
    ],
  ] as const
  const logs = [
    [t('Accepted logs'), formatNumber(data.display_logs.accepted, locale)],
    [t('Written logs'), formatNumber(data.display_logs.written, locale)],
    [t('Pending logs'), formatNumber(data.display_logs.pending, locale)],
    [t('Dropped logs'), formatNumber(data.display_logs.dropped, locale)],
    [t('Failed logs'), formatNumber(data.display_logs.failed, locale)],
    [t('Log batches'), formatNumber(data.display_logs.batches, locale)],
    [
      t('Failed log batches'),
      formatNumber(data.display_logs.failed_batches, locale),
    ],
    [
      t('Buffered log data'),
      formatBytes(data.display_logs.buffered_bytes, locale),
    ],
  ] as const

  return (
    <div className='space-y-4'>
      <div className='bg-card grid gap-4 rounded-xl border p-4 sm:grid-cols-2 2xl:grid-cols-4'>
        <StatCard
          title={t('Shared queue length')}
          icon={ListTodo}
          value={
            queue.available ? formatNumber(queue.stream_length, locale) : '—'
          }
          description={t('Redis stream across all nodes')}
          tone='accent-1'
        />
        <StatCard
          title={t('Shared pending events')}
          icon={Clock3}
          value={queue.available ? formatNumber(queue.pending, locale) : '—'}
          description={t('Delivered events awaiting acknowledgement')}
          tone='accent-2'
        />
        <StatCard
          title={t('Committed events on this node')}
          icon={CheckCircle2}
          value={formatNumber(accounting.committed_events, locale)}
          description={t('{{count}} committed batches', {
            count: accounting.committed_batches,
          })}
          tone='accent-3'
        />
        <StatCard
          title={t('Average batch commit')}
          icon={Activity}
          value={
            accounting.committed_batches > 0
              ? `${formatNumber(averageCommit, locale)} ms`
              : '—'
          }
          description={t('Cumulative average since this process started')}
          tone='accent-1'
        />
      </div>
      {!queue.available && (
        <Alert>
          <AlertDescription>
            <p>
              {t(
                'Shared queue metrics are unavailable. A zero backlog has not been confirmed.'
              )}
            </p>
            {queue.error === 'redis_disabled' && (
              <p>{t('Redis is disabled on this node.')}</p>
            )}
            {queue.error === 'consumer_group_missing' && (
              <p>{t('The billing consumer group has not been created yet.')}</p>
            )}
            {queue.error === 'redis_queue_unavailable' && (
              <p>{t('Redis queue sampling failed.')}</p>
            )}
          </AlertDescription>
        </Alert>
      )}
      {accounting.lost > 0 && (
        <Alert variant='destructive'>
          <AlertDescription>
            {t(
              'This node has recorded billing events that could not be queued or persisted. Review the request logs for reconciliation.'
            )}
          </AlertDescription>
        </Alert>
      )}
      <div className='grid items-start gap-4 lg:grid-cols-2'>
        <Card>
          <CardHeader>
            <CardTitle>{t('Accounting on this node')}</CardTitle>
            <CardDescription>
              {t(
                'Cumulative counters reset when this process restarts. They are not cluster totals.'
              )}
            </CardDescription>
          </CardHeader>
          <CardContent>
            <dl className='divide-y'>
              {counters.map(([label, value]) => (
                <div
                  key={label}
                  className='flex items-start justify-between gap-4 py-2.5'
                >
                  <dt className='text-muted-foreground text-sm'>{label}</dt>
                  <dd className='shrink-0 text-sm font-medium tabular-nums'>
                    {formatNumber(value, locale)}
                  </dd>
                </div>
              ))}
            </dl>
            <p className='text-muted-foreground mt-3 text-xs'>
              {t('Last commit')}: {formatTimestamp(accounting.last_commit_unix)}
            </p>
          </CardContent>
        </Card>
        <div className='space-y-4'>
          <Card>
            <CardHeader>
              <CardTitle>{t('Display logs on this node')}</CardTitle>
              <CardDescription>
                {t(
                  'Financial statistics are committed separately from display logs.'
                )}
              </CardDescription>
            </CardHeader>
            <CardContent>
              <dl className='divide-y'>
                {logs.map(([label, value]) => (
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
                {t('Last error')}:{' '}
                {formatTimestamp(data.display_logs.last_error_at)}
              </p>
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>{t('Shared dead-letter queue')}</CardTitle>
              <CardDescription>
                {t('Events waiting for investigation or an explicit replay.')}
              </CardDescription>
            </CardHeader>
            <CardContent className='flex flex-wrap items-center justify-between gap-3'>
              <span className='text-2xl font-semibold tabular-nums'>
                {queue.available
                  ? formatNumber(queue.dead_letters, locale)
                  : '—'}
              </span>
              <Badge
                className='h-auto max-w-full whitespace-normal'
                variant={queue.available ? 'outline' : 'warning'}
              >
                {queue.available
                  ? t('Sampled at {{time}}', {
                      time: formatTimestamp(queue.sampled_at),
                    })
                  : t('Sample unavailable at {{time}}', {
                      time: formatTimestamp(queue.sampled_at),
                    })}
              </Badge>
            </CardContent>
          </Card>
        </div>
      </div>
    </div>
  )
}
