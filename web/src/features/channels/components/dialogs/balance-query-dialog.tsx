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
import { useIsFetching, useQueryClient } from '@tanstack/react-query'
import { Loader2, RefreshCw, DollarSign } from 'lucide-react'
import {
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useRef,
  useState,
} from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  CodeBlock,
  CodeBlockCopyButton,
} from '@/components/ai-elements/code-block'
import { Dialog } from '@/components/dialog'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { IconBadge } from '@/components/ui/icon-badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'

import { getCodexUsage, updateChannelBalance } from '../../api'
import { channelsQueryKeys } from '../../lib'
import { formatChannelBalanceSummary } from '../../lib/channel-balance'
import { ChannelBalanceDetails } from '../channel-balance-details'
import { useChannels } from '../channels-provider'
import {
  CodexUsageDialog,
  type CodexUsageDialogData,
} from './codex-usage-dialog'
import { useDialogRequestOwner } from './use-dialog-request-owner'

type BalanceQueryDialogProps = {
  initialRawResponse?: string
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function BalanceQueryDialog(props: BalanceQueryDialogProps) {
  const { t, i18n } = useTranslation()
  const { currentRow, setCurrentRow } = useChannels()
  const queryClient = useQueryClient()
  const { scope, generation, captureOwner, isCurrent, invalidate } =
    useDialogRequestOwner(props.open, currentRow?.id)
  const latestRow = useRef(currentRow)
  useLayoutEffect(() => {
    latestRow.current = currentRow
  }, [currentRow])
  const usageRequest = useRef(0)
  const balanceRequest = useRef(0)
  const [isUpdatingBalance, setIsQuerying] = useState(false)
  const codexUsageQueryKey = [
    'channel-codex-usage',
    currentRow?.id,
    scope,
    generation,
  ]
  const isFetchingUsage = useIsFetching({ queryKey: codexUsageQueryKey }) > 0
  const isQuerying = isUpdatingBalance || isFetchingUsage
  const [balance, setBalance] = useState<number | null>(null)
  const [balanceUpdatedTime, setBalanceUpdatedTime] = useState<number | null>(
    null
  )
  const [rawResponse, setRawResponse] = useState<string | null>(
    props.initialRawResponse ?? null
  )
  const [codexUsageResponse, setCodexUsageResponse] =
    useState<CodexUsageDialogData | null>(null)
  const [displayGeneration, setDisplayGeneration] = useState(generation)
  if (displayGeneration !== generation) {
    setDisplayGeneration(generation)
    setBalance(null)
    setBalanceUpdatedTime(null)
    setRawResponse(props.initialRawResponse ?? null)
    setCodexUsageResponse(null)
    setIsQuerying(false)
  }

  const isCodex = currentRow?.type === 57

  const handleQueryCodexUsage = () => {
    const row = currentRow
    const owner = captureOwner()
    if (!row || !owner) return
    const request = ++usageRequest.current
    return queryClient
      .fetchQuery({
        queryKey: codexUsageQueryKey,
        queryFn: async () => {
          const res = await getCodexUsage(row.id)
          if (!res.success) {
            throw createServerError(res, t('Failed to fetch usage'))
          }
          return res
        },
        staleTime: 0,
        retry: false,
        meta: { errorToast: false },
      })
      .then((response) => {
        if (isCurrent(owner) && request === usageRequest.current) {
          setCodexUsageResponse(response)
        }
      })
      .catch((error: unknown) => {
        if (!isCurrent(owner) || request !== usageRequest.current) return
        handleServerError(error, t('Failed to fetch usage'))
      })
  }

  const queryCodexOnOpen = useEffectEvent(() => {
    void handleQueryCodexUsage()
  })
  useEffect(() => {
    if (!isCodex) return
    if (!props.open) return
    queryCodexOnOpen()
  }, [props.open, isCodex, currentRow?.id, generation])

  if (!currentRow) return null

  const handleQueryBalance = async () => {
    const owner = captureOwner()
    if (!owner) return
    const row = currentRow
    const request = ++balanceRequest.current
    setIsQuerying(true)
    try {
      const response = await updateChannelBalance(row.id)
      if (!isCurrent(owner) || request !== balanceRequest.current) return
      if (response.success && response.balance !== undefined) {
        const newBalance = response.balance
        const now = Math.floor(Date.now() / 1000)

        setBalance(newBalance)
        setBalanceUpdatedTime(now)
        toast.success(t('Balance updated successfully'))

        // Update currentRow immediately with new balance and timestamp
        const selectedRow = latestRow.current
        if (selectedRow?.id === row.id) {
          setCurrentRow({
            ...selectedRow,
            balance: newBalance,
            balance_updated_time: now,
            balance_detail:
              response.balance_detail ?? selectedRow.balance_detail,
          })
        }

        // Invalidate queries to refresh the table
        await queryClient.invalidateQueries({
          queryKey: channelsQueryKeys.lists(),
        })
        if (!isCurrent(owner) || request !== balanceRequest.current) return
        setRawResponse(null)
      } else if (response.success && response.raw_response !== undefined) {
        setRawResponse(response.raw_response)
      } else {
        handleServerError(response, t('Failed to query balance'))
      }
    } catch (error: unknown) {
      if (!isCurrent(owner) || request !== balanceRequest.current) return
      handleServerError(error, t('Failed to query balance'))
    } finally {
      if (isCurrent(owner) && request === balanceRequest.current) {
        setIsQuerying(false)
      }
    }
  }

  const handleClose = () => {
    invalidate()
    setBalance(null)
    setBalanceUpdatedTime(null)
    setRawResponse(null)
    setCodexUsageResponse(null)
    props.onOpenChange(false)
  }

  // The detail is the upstream's own currency and limits, kept on the row.
  const formatBalance = (bal: number) =>
    formatChannelBalanceSummary(currentRow.balance_detail, bal, {
      digitsLarge: 2,
      digitsSmall: 4,
      abbreviate: false,
      locale: toIntlLocale(i18n.resolvedLanguage || i18n.language),
    })

  const formatDate = (timestamp: number) => {
    if (!timestamp) return 'Never'
    return formatTimestampToDate(timestamp)
  }

  if (isCodex) {
    return (
      <CodexUsageDialog
        open={props.open}
        onOpenChange={(v) => {
          if (!v) handleClose()
        }}
        channelName={currentRow.name}
        channelId={currentRow.id}
        response={codexUsageResponse}
        onRefresh={handleQueryCodexUsage}
        isRefreshing={isQuerying}
      />
    )
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={handleClose}
      title={t('Query Balance')}
      description={
        <>
          {t('Update balance for:')}
          <strong>{currentRow.name}</strong>
        </>
      }
      contentHeight='auto'
      bodyClassName='space-y-4'
      footer={
        <Button variant='outline' onClick={handleClose} disabled={isQuerying}>
          {t('Close')}
        </Button>
      }
    >
      <div className='space-y-4 py-4'>
        {rawResponse !== null ? (
          <>
            <Alert>
              <AlertTitle>{t('Balance response not recognized')}</AlertTitle>
              <AlertDescription>
                {t(
                  'The upstream response is valid JSON, but it does not match the OpenAI credit_summary format. The channel balance was not updated.'
                )}
              </AlertDescription>
            </Alert>
            <CodeBlock
              code={rawResponse}
              language='json'
              maxExpandedLines={24}
              showLineNumbers
              title={t('Upstream JSON response')}
            >
              <CodeBlockCopyButton />
            </CodeBlock>
          </>
        ) : (
          <>
            {/* Current Balance Display */}
            <div className='bg-muted/50 rounded-lg border p-4'>
              <div className='text-muted-foreground mb-2 flex items-center gap-2 text-sm'>
                <IconBadge tone='success' size='xs'>
                  <DollarSign />
                </IconBadge>
                <span>{t('Current Balance')}</span>
              </div>
              <div className='text-2xl font-bold'>
                {balance !== null
                  ? formatBalance(balance)
                  : formatBalance(currentRow.balance)}
              </div>
              <ChannelBalanceDetails
                result={currentRow.balance_detail}
                className='mt-2'
              />
              <div className='text-muted-foreground mt-2 text-xs'>
                {t('Last updated:')}{' '}
                {formatDate(
                  balanceUpdatedTime ?? currentRow.balance_updated_time
                )}
              </div>
            </div>
          </>
        )}

        {/* Balance Update Button */}
        <Button
          className='w-full'
          onClick={handleQueryBalance}
          disabled={isQuerying}
        >
          {isQuerying && <Loader2 className='mr-2 h-4 w-4 animate-spin' />}
          {!isQuerying && <RefreshCw className='mr-2 h-4 w-4' />}
          {isQuerying ? t('Querying...') : t('Update Balance')}
        </Button>
      </div>
    </Dialog>
  )
}
