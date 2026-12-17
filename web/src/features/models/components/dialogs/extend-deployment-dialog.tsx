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
import { useQueryClient } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Separator } from '@/components/ui/separator'
import { handleServerError } from '@/lib/handle-server-error'

import { estimatePrice, extendDeployment, getDeployment } from '../../api'
import {
  deploymentListPrefix,
  deploymentLookupKey,
  deploymentOwnerIsCurrent,
  requireDeploymentData,
  requireDeploymentDetails,
  useDeploymentCheck,
  writeOwnedDeployment,
  type DeploymentReadScope,
} from '../../lib/deployment-session'

function toInt(value: unknown, fallback: number) {
  const n = typeof value === 'number' ? value : Number(value)
  return Number.isFinite(n) ? Math.max(0, Math.round(n)) : fallback
}

function isPositiveInt(value: unknown): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value > 0
}

async function loadEstimateInputs(
  deploymentId: string | number,
  signal: AbortSignal
) {
  const details = await requireDeploymentDetails(deploymentId, () =>
    getDeployment(deploymentId, signal)
  )
  const { hardware_id, gpus_per_container, total_containers, locations } =
    details
  if (
    !isPositiveInt(hardware_id) ||
    !isPositiveInt(gpus_per_container) ||
    !isPositiveInt(total_containers) ||
    !Array.isArray(locations) ||
    !locations.length
  )
    throw new Error('Deployment estimate unavailable')
  const locationIds = locations.map((loc: unknown) =>
    loc && typeof loc === 'object' && 'id' in loc ? loc.id : undefined
  )
  if (!locationIds.every(isPositiveInt))
    throw new Error('Deployment locations unavailable')
  return {
    hardware_id,
    gpus_per_container,
    replica_count: total_containers,
    location_ids: locationIds,
  }
}

export function ExtendDeploymentDialog({
  open,
  onOpenChange,
  deploymentId,
  canDispatch,
  reportCommandError,
  scope,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  deploymentId: string | number
  canDispatch: (id: string | number) => boolean
  reportCommandError: (
    id: string | number,
    error: unknown,
    label: string
  ) => void
  scope: DeploymentReadScope
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [hours, setHours] = useState(1)
  const [isSubmitting, setIsSubmitting] = useState(false)

  const submitting = useRef(false)
  const detailsCheck = useDeploymentCheck(
    scope,
    deploymentLookupKey(scope, 'extend-details', deploymentId),
    open && !!deploymentId,
    (signal) => loadEstimateInputs(deploymentId, signal)
  )
  const priceParams = detailsCheck.data

  const quote = useDeploymentCheck(
    scope,
    deploymentLookupKey(
      scope,
      'extension-quote',
      deploymentId,
      hours,
      priceParams
    ),
    open && detailsCheck.ready && !!priceParams && hours > 0,
    async () => {
      if (!priceParams) throw new Error('Quote unavailable')
      const data = await requireDeploymentData(() =>
        estimatePrice({
          ...priceParams,
          duration_hours: hours,
          currency: 'usdc',
        })
      )
      if (
        data.estimation_valid !== true ||
        typeof data.estimated_cost !== 'number' ||
        !Number.isFinite(data.estimated_cost) ||
        data.estimated_cost < 0 ||
        typeof data.currency !== 'string' ||
        data.currency.toLowerCase() !== 'usdc'
      )
        throw new Error('Quote unavailable')
      return `${data.estimated_cost} USDC`
    }
  )
  const canSubmit =
    !!deploymentId &&
    hours > 0 &&
    detailsCheck.ready &&
    quote.ready &&
    !isSubmitting

  const onSubmit = async () => {
    if (
      !open ||
      !deploymentId ||
      submitting.current ||
      hours <= 0 ||
      !canDispatch(deploymentId) ||
      !detailsCheck.current() ||
      !quote.current()
    )
      return
    submitting.current = true
    setIsSubmitting(true)
    try {
      const res = await writeOwnedDeployment(
        scope,
        () =>
          canDispatch(deploymentId) &&
          detailsCheck.current() &&
          quote.current(),
        (config) => extendDeployment(deploymentId, hours, config)
      )
      if (!canDispatch(deploymentId)) return
      if (res.success) {
        toast.success(t('Extended successfully'))
        void queryClient.invalidateQueries({
          queryKey: deploymentListPrefix(scope.owner),
        })
        onOpenChange(false)
      } else {
        handleServerError(res, t('Extend failed'))
      }
    } catch (err) {
      reportCommandError(deploymentId, err, t('Extend failed'))
    } finally {
      submitting.current = false
      if (deploymentOwnerIsCurrent(scope.owner)) setIsSubmitting(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('Extend deployment')}
      contentClassName='sm:max-w-lg'
      footerClassName='mt-4'
      contentHeight='auto'
      bodyClassName='space-y-4'
      footer={
        <>
          <Button variant='outline' onClick={() => onOpenChange(false)}>
            {t('Cancel')}
          </Button>
          <Button onClick={() => void onSubmit()} disabled={!canSubmit}>
            {isSubmitting ? (
              <Loader2 className='mr-2 h-4 w-4 animate-spin' />
            ) : null}
            {t('Extend')}
          </Button>
        </>
      }
    >
      {detailsCheck.pending ? (
        <div className='flex items-center justify-center py-10'>
          <Loader2 className='text-muted-foreground h-6 w-6 animate-spin' />
        </div>
      ) : !detailsCheck.ready ? (
        <div role='alert'>
          {t('Failed to load')}
          <Button
            type='button'
            size='sm'
            variant='outline'
            onClick={detailsCheck.retry}
          >
            {t('Retry')}
          </Button>
        </div>
      ) : (
        <div className='space-y-4'>
          <div className='text-muted-foreground text-sm'>
            {t('Deployment ID')}:{' '}
            <span className='font-mono'>{deploymentId}</span>
          </div>

          <div className='space-y-2'>
            <div className='text-sm font-medium'>{t('Duration (hours)')}</div>
            <Input
              type='number'
              min={1}
              value={hours}
              onChange={(e) => setHours(toInt(e.target.value, 1))}
            />
            <div className='text-muted-foreground text-xs'>
              {t('This will extend the deployment by the specified hours.')}
            </div>
          </div>

          <Separator />

          <div className='space-y-1'>
            <div className='text-sm font-medium'>{t('Estimated cost')}</div>
            <div className='text-muted-foreground text-sm' role='status'>
              {quote.pending ? (
                <span className='inline-flex items-center gap-2'>
                  <Loader2 className='h-4 w-4 animate-spin' />
                  {t('Calculating...')}
                </span>
              ) : quote.ready ? (
                quote.data
              ) : (
                <>
                  {t('Unable to estimate price for this deployment.')}
                  <Button
                    type='button'
                    size='sm'
                    variant='outline'
                    onClick={priceParams ? quote.retry : detailsCheck.retry}
                  >
                    {t('Retry')}
                  </Button>
                </>
              )}
            </div>
          </div>
        </div>
      )}
    </Dialog>
  )
}
