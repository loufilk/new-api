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
import { useEffect, useState, useRef } from 'react'
import { useTranslation } from 'react-i18next'

import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { DialogFooter } from '@/components/ui/dialog'
import { getAuthSessionEpoch } from '@/lib/auth-session'

import {
  decideTransfer,
  getTransferQuote,
  type TransferDecision,
} from '../lib/key-transfer'
import type { ApiKey } from '../types'
import { useApiKeys } from './api-keys-provider'
import type { KeyGroupCard } from './key-group-cards'

export function KeyTransferReview({
  entry,
  groups,
  onClose,
  onReload,
}: {
  entry: ApiKey
  groups: KeyGroupCard[]
  onClose: () => void
  onReload: () => Promise<void>
}) {
  const { t } = useTranslation()
  const { triggerRefresh } = useApiKeys()
  const epoch = getAuthSessionEpoch()
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState(false)
  const pending = useRef(false)
  const mounted = useRef(false)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])
  // Do not replace the offer while the owner is reading it or retry a decision.
  const query = useQuery({
    queryKey: [
      'key-transfer',
      epoch,
      entry.id,
      entry.pending_transfer_id,
      entry.settings_version,
    ],
    queryFn: ({ signal }) => getTransferQuote(entry, signal, epoch),
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    staleTime: Infinity,
    gcTime: 0,
    meta: { errorToast: false, redirectOnInternalServerError: false },
  })
  const quote = query.data
  const groupLabel = (id: string) =>
    groups.find((g) => g.id === id)?.label || id
  async function decide(choice: TransferDecision) {
    if (
      !quote ||
      pending.current ||
      failed ||
      epoch !== getAuthSessionEpoch()
    ) {
      return
    }
    pending.current = true
    setBusy(true)
    try {
      await decideTransfer(entry.id, quote, choice, epoch)
      if (epoch !== getAuthSessionEpoch()) return
      triggerRefresh()
      if (mounted.current) onClose()
    } catch {
      // Even an ambiguous write result requires a fresh read before another choice.
      if (mounted.current && epoch === getAuthSessionEpoch()) setFailed(true)
    } finally {
      if (mounted.current) setBusy(false)
    }
  }
  if (query.isPending) {
    return <LoadingState inline size='sm' message={t('Loading...')} />
  }
  if (!quote || failed || query.isError) {
    return (
      <div className='flex items-center justify-between gap-2 px-4 py-5 text-sm sm:px-6'>
        <p role='alert'>
          {t('Reload this key to check its current group and price.')}
        </p>
        <Button type='button' variant='outline' onClick={() => void onReload()}>
          {t('Reload')}
        </Button>
      </div>
    )
  }
  return (
    <>
      <div className='min-h-0 space-y-3 overflow-y-auto px-4 py-5 text-sm wrap-anywhere sm:px-6'>
        <p className='font-medium'>{entry.name}</p>
        {quote.available && quote.successor ? (
          <>
            <p>
              {groupLabel(quote.group)} → {groupLabel(quote.successor)}
            </p>
            <p>
              {t('From {{old}}× to {{new}}×', {
                old: String(quote.original_ratio),
                new: String(quote.target_ratio),
              })}
            </p>
          </>
        ) : (
          <p>{t('The replacement group is unavailable.')}</p>
        )}
        <p className='text-muted-foreground'>
          {t(
            'Declining keeps the key paused in its current group and turns off automatic transfer.'
          )}
        </p>
      </div>
      <DialogFooter className='m-0 shrink-0 gap-2 px-4 pt-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] sm:flex-wrap sm:px-6'>
        <Button type='button' variant='ghost' disabled={busy} onClick={onClose}>
          {t('Cancel')}
        </Button>
        <Button
          type='button'
          variant='outline'
          disabled={busy}
          onClick={() => void decide('decline')}
        >
          {t('Decline and stay paused')}
        </Button>
        {quote.available && (
          <Button
            type='button'
            disabled={busy}
            onClick={() => void decide('confirm')}
          >
            {t('Confirm transfer and enable')}
          </Button>
        )}
      </DialogFooter>
    </>
  )
}
