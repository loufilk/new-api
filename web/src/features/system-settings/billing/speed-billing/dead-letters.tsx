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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { RotateCcw } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, formatQuota, formatTimestamp } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { useSystemConfigStore } from '@/stores/system-config-store'

import {
  getSpeedBillingDeadLetters,
  replayFailedSpeedBilling,
  replaySpeedBillingDeadLetter,
  type SpeedBillingDeadLetter,
  type SpeedBillingStatus,
} from './api'

export function SpeedBillingDeadLetters(props: {
  userId: number
  redisEnabled: boolean
  failed?: SpeedBillingStatus['failed']
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  useSystemConfigStore((state) => state.config.currency)
  const client = useQueryClient()
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const queryKey = ['speed-billing-dead-letters', props.userId] as const
  const query = useQuery({
    queryKey,
    queryFn: ({ signal }) => getSpeedBillingDeadLetters(signal),
    enabled: props.redisEnabled,
    retry: false,
    staleTime: 0,
    refetchOnMount: 'always',
    meta: { errorToast: false, redirectOnInternalServerError: false },
  })
  const mutation = useMutation({
    mutationFn: replaySpeedBillingDeadLetter,
    retry: false,
    onSuccess: async () => {
      setSelectedId(null)
      toast.success(t('Billing event queued for replay'))
      await Promise.all([
        client.invalidateQueries({ queryKey }),
        client.invalidateQueries({
          queryKey: ['speed-billing-status', props.userId],
        }),
      ])
    },
    onError: (error) => handleServerError(error),
  })
  const [confirmAll, setConfirmAll] = useState(false)
  const failedTotal = props.failed?.total ?? 0
  const inboxReview = props.failed?.inbox_review ?? 0
  const replayAll = useMutation({
    mutationFn: replayFailedSpeedBilling,
    retry: false,
    onSuccess: async (result) => {
      setConfirmAll(false)
      toast.success(
        t('{{count}} charges queued for replay', { count: result.replayed }),
        result.remaining > 0
          ? {
              description: t(
                '{{count}} failed charges remain. Replay again, or inspect the entries that cannot be read.',
                { count: result.remaining }
              ),
            }
          : undefined
      )
      await Promise.all([
        client.invalidateQueries({ queryKey }),
        client.invalidateQueries({
          queryKey: ['speed-billing-status', props.userId],
        }),
      ])
    },
    onError: (error) => handleServerError(error),
  })
  const selected = query.data?.find((row) => row.id === selectedId)
  const canReplay = (row: SpeedBillingDeadLetter) =>
    /^[0-9]+-[0-9]+$/.test(row.id) &&
    Boolean(row.event.event_id) &&
    Boolean(row.event.request_id) &&
    row.event.user_id > 0
  const columns: StaticDataTableColumn<SpeedBillingDeadLetter>[] = [
    {
      id: 'request',
      header: t('Request ID'),
      className: 'min-w-56',
      cell: (row) => (
        <div className='flex min-w-0 items-center gap-1'>
          <div className='min-w-0 flex-1'>
            <p
              className='truncate font-mono text-xs'
              title={row.event.request_id}
            >
              {row.event.request_id || t('Unavailable')}
            </p>
            <p
              className='text-muted-foreground mt-1 truncate text-xs'
              title={row.event.event_id}
            >
              {row.event.event_id || row.id}
            </p>
          </div>
          {row.event.request_id && (
            <CopyButton
              value={row.event.request_id}
              size='sm'
              aria-label={t('Copy request ID')}
            />
          )}
        </div>
      ),
    },
    {
      id: 'account',
      header: t('User / Key'),
      cell: (row) =>
        `${formatNumber(row.event.user_id, locale)} / ${formatNumber(row.event.token_id, locale)}`,
    },
    {
      id: 'model',
      header: t('Model'),
      cell: (row) => row.event.model_name || '—',
    },
    {
      id: 'quota',
      header: t('Charge (negative = refund)'),
      cell: (row) => (
        <div className='space-y-1 tabular-nums'>
          <span>{formatQuota(row.event.quota)}</span>
          {row.event.adjustment && (
            <Badge variant='outline'>{t('Adjustment')}</Badge>
          )}
        </div>
      ),
    },
    { id: 'attempts', header: t('Attempts'), cell: (row) => row.attempts },
    {
      id: 'created',
      header: t('Created At'),
      cell: (row) => formatTimestamp(row.event.created_at),
    },
    {
      id: 'error',
      header: t('Last error'),
      className: 'min-w-48 max-w-72',
      cell: (row) => (
        <p className='text-destructive max-w-72 text-xs break-words whitespace-normal'>
          {row.error || '—'}
        </p>
      ),
    },
    {
      id: 'actions',
      header: t('Actions'),
      cell: (row) => (
        <Button
          variant='outline'
          size='sm'
          disabled={mutation.isPending || !canReplay(row)}
          aria-label={t('Replay billing event {{id}}', { id: row.id })}
          onClick={() => {
            mutation.reset()
            setSelectedId(row.id)
          }}
        >
          <RotateCcw aria-hidden='true' />
          {t('Replay')}
        </Button>
      ),
    },
  ]
  let content = <LoadingState className='min-h-32' />
  if (!props.redisEnabled) {
    content = (
      <EmptyState
        className='min-h-32'
        title={t('Redis replay is unavailable')}
        description={t(
          'This node is not configured to use a shared Redis queue.'
        )}
      />
    )
  } else if (query.isError) {
    content = (
      <ErrorState
        className='min-h-32'
        title={t('Failed to load billing dead letters')}
        onRetry={() => void query.refetch()}
      />
    )
  } else if (query.isFetchedAfterMount && query.data?.length === 0) {
    content = (
      <EmptyState
        className='min-h-32'
        title={t('No billing dead letters')}
        description={t('No failed events are waiting in the shared queue.')}
      />
    )
  } else if (query.isFetchedAfterMount && query.data) {
    content = (
      <StaticDataTable
        data={query.data}
        columns={columns}
        getRowKey={(row) => row.id}
        tableClassName='min-w-[60rem]'
        tableProps={{ 'aria-label': t('Failed billing events') }}
      />
    )
  }
  return (
    <Card>
      <CardHeader>
        <div className='flex flex-wrap items-start justify-between gap-3'>
          <div className='min-w-0 space-y-1'>
            <CardTitle>{t('Failed billing events')}</CardTitle>
            <CardDescription>
              {t(
                'Latest 50 shared dead letters. Replay preserves the original event ID and account.'
              )}
            </CardDescription>
          </div>
          <div className='flex flex-wrap items-center gap-2'>
            {failedTotal > 0 && (
              <Button
                size='sm'
                disabled={replayAll.isPending || mutation.isPending}
                onClick={() => setConfirmAll(true)}
              >
                <RotateCcw aria-hidden='true' />
                {t('Replay all ({{count}})', { count: failedTotal })}
              </Button>
            )}
            <Button
              size='sm'
              variant='outline'
              disabled={
                !props.redisEnabled || query.isFetching || mutation.isPending
              }
              onClick={() => void query.refetch()}
            >
              {t('Refresh failed events')}
            </Button>
          </div>
        </div>
      </CardHeader>
      <CardContent className='min-w-0 space-y-3'>
        {inboxReview > 0 && (
          <Alert>
            <AlertDescription>
              {t(
                '{{count}} charges in the durable inbox stopped after repeated failures. They are not listed below, but Replay all includes them.',
                { count: inboxReview }
              )}
            </AlertDescription>
          </Alert>
        )}
        {content}
        <ConfirmDialog
          open={confirmAll}
          onOpenChange={(open) => {
            if (!replayAll.isPending) setConfirmAll(open)
          }}
          title={t('Replay all failed charges?')}
          desc={t(
            'Up to 1,000 charges are queued again, oldest first. Every charge keeps its original ID, so none is applied twice.'
          )}
          confirmText={t('Queue replay')}
          isLoading={replayAll.isPending}
          handleConfirm={() => {
            if (!replayAll.isPending) replayAll.mutate()
          }}
        />
        <ConfirmDialog
          open={selectedId !== null}
          onOpenChange={(open) => {
            if (!open && !mutation.isPending) setSelectedId(null)
          }}
          title={t('Replay this billing event?')}
          desc={t(
            'The worker will retry the original charge or refund. Existing event receipts prevent the same event from being applied twice.'
          )}
          confirmText={t('Queue replay')}
          isLoading={mutation.isPending}
          disabled={
            !selected ||
            !canReplay(selected) ||
            query.isFetching ||
            query.isError
          }
          handleConfirm={() => {
            if (
              selected &&
              canReplay(selected) &&
              !mutation.isPending &&
              !query.isFetching &&
              !query.isError
            ) {
              mutation.mutate(selected.id)
            }
          }}
        >
          {selected && (
            <div className='bg-muted rounded-lg p-3 text-sm'>
              <p className='font-mono text-xs break-all'>
                {selected.event.event_id}
              </p>
              <p className='mt-2'>
                {t('User / Key')}:{' '}
                {formatNumber(selected.event.user_id, locale)} /{' '}
                {formatNumber(selected.event.token_id, locale)}
              </p>
              <p>
                {t('Charge (negative = refund)')}:{' '}
                {formatQuota(selected.event.quota)}
              </p>
            </div>
          )}
          {mutation.isError && (
            <Alert variant='destructive'>
              <AlertDescription>
                {getServerErrorMessage(mutation.error)}
              </AlertDescription>
            </Alert>
          )}
        </ConfirmDialog>
      </CardContent>
    </Card>
  )
}
