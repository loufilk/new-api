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
import { z } from 'zod'

import { CopyButton } from '@/components/copy-button'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { USDT_NETWORKS } from './usdt-settings-api'

const receiptList = z.array(
  z.object({
    id: z.string().regex(/^[a-f0-9]{32}$/),
    user_id: z.number().int().positive(),
    amount: z.string(),
    bonus: z.string(),
    usdt_amount: z.string(),
    created_at: z.number().int(),
    completed_at: z.number().int(),
    network: z.enum(['bsc', 'polygon', 'tron']),
    status: z.enum([
      'creating',
      'pending',
      'confirming',
      'paid',
      'expired',
      'review',
      'failed',
    ]),
  })
)

function receiptTone(status: string) {
  if (status === 'review') return 'destructive'
  if (status === 'paid') return 'secondary'
  return 'outline'
}

export function UsdtReceipts() {
  const { t, i18n } = useTranslation()
  const userId = useAuthStore((state) => state.auth.user?.id)
  const [draft, setDraft] = useState('')
  const [{ search, review }, setFilters] = useState({
    search: '',
    review: false,
  })
  const query = draft.trim()
  const valid = !query || /^(?:[a-f0-9]{32}|[1-9]\d{0,18})$/i.test(query)
  const receipts = useQuery({
    queryKey: ['usdt-receipts', userId, search, review],
    queryFn: async ({ signal }) => {
      const response = await api.get('/api/option/usdt/orders', {
        signal,
        params: { q: search || undefined, review: review ? '1' : undefined },
      })
      return receiptList.parse(requireServerSuccess(response.data)?.data)
    },
    retry: false,
    gcTime: 0,
    meta: { errorToast: false },
  })
  function applyFilters(nextReview: boolean) {
    if (!valid) return
    if (query === search && nextReview === review) {
      void receipts.refetch()
      return
    }
    setFilters({ search: query, review: nextReview })
  }
  const status = {
    creating: t('Preparing USDT order'),
    pending: t('Awaiting transfer'),
    confirming: t('Confirming on chain'),
    paid: t('Credited'),
    expired: t('Expired'),
    review: t('Manual review'),
    failed: t('Failed'),
  }
  const timestamp = (seconds: number) =>
    new Date(seconds * 1000).toLocaleString(
      toIntlLocale(i18n.resolvedLanguage || i18n.language)
    )
  return (
    <div className='min-w-0 space-y-3'>
      <form
        className='flex flex-wrap items-center gap-2'
        onSubmit={(event) => {
          event.preventDefault()
          applyFilters(review)
        }}
      >
        <Input
          className='min-w-0 grow basis-52'
          aria-label={t('Order ID or user ID')}
          placeholder={t('Order ID or user ID')}
          value={draft}
          maxLength={48}
          onChange={(e) => setDraft(e.target.value)}
          aria-invalid={!valid}
        />
        <Button
          type='submit'
          size='sm'
          disabled={!valid || receipts.isFetching}
        >
          {search === query ? t('Refresh') : t('Search')}
        </Button>
        <Button
          type='button'
          size='sm'
          variant='outline'
          onClick={() => {
            setDraft('')
            setFilters({ search: '', review: false })
          }}
        >
          {t('Reset')}
        </Button>
        <label className='flex items-center gap-2 text-sm sm:ml-auto'>
          <Switch
            aria-label={t('Manual review')}
            checked={review}
            disabled={!valid}
            onCheckedChange={applyFilters}
          />
          {t('Manual review')}
        </label>
      </form>
      {!valid && (
        <p className='text-destructive text-sm' role='alert'>
          {t('Enter a full order ID or a numeric user ID.')}
        </p>
      )}
      <p className='text-muted-foreground text-xs'>
        {t(
          'Latest 50 matching USDT orders. Read only. No automatic credit or retry.'
        )}
      </p>
      {receipts.isError && (
        <ErrorState
          title={t('Could not load USDT orders.')}
          onRetry={valid ? () => applyFilters(review) : undefined}
        />
      )}
      {receipts.isPending && <LoadingState inline />}
      {receipts.isSuccess && !receipts.data.length && (
        <p role='status' className='py-4 text-sm'>
          {t('No matching orders')}
        </p>
      )}
      {receipts.isSuccess && receipts.data.length > 0 && (
        <div className='overflow-x-auto rounded-lg border'>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('Order ID')}</TableHead>
                <TableHead>{t('User ID')}</TableHead>
                <TableHead>{t('Payment network')}</TableHead>
                <TableHead>USDT</TableHead>
                <TableHead>{t('Recharge principal (CNY)')}</TableHead>
                <TableHead>{t('Separate bonus credit')}</TableHead>
                <TableHead>{t('Status')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {receipts.data.map((order) => (
                <TableRow key={order.id}>
                  <TableCell>
                    <div className='flex items-center gap-1'>
                      <span className='font-mono text-xs select-all'>
                        {order.id}
                      </span>
                      <CopyButton
                        value={order.id}
                        aria-label={t('Copy order ID')}
                      />
                    </div>
                    <span className='text-muted-foreground text-xs'>
                      {timestamp(order.created_at)}
                    </span>
                  </TableCell>
                  <TableCell>#{order.user_id}</TableCell>
                  <TableCell>
                    {
                      USDT_NETWORKS.find((item) => item.id === order.network)
                        ?.label
                    }
                  </TableCell>
                  <TableCell className='font-mono select-all'>
                    {order.usdt_amount || '—'}
                  </TableCell>
                  <TableCell className='tabular-nums'>{order.amount}</TableCell>
                  <TableCell className='tabular-nums'>{order.bonus}</TableCell>
                  <TableCell>
                    <Badge variant={receiptTone(order.status)}>
                      {status[order.status]}
                    </Badge>
                    {order.status === 'paid' && order.completed_at > 0 && (
                      <div className='text-muted-foreground mt-1 text-xs'>
                        {timestamp(order.completed_at)}
                      </div>
                    )}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </div>
  )
}
