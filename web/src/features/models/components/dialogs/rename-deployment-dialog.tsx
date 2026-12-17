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
import { handleServerError } from '@/lib/handle-server-error'

import { checkClusterNameAvailability, updateDeploymentName } from '../../api'
import {
  deploymentListPrefix,
  deploymentLookupKey,
  deploymentOwnerIsCurrent,
  requireDeploymentData,
  useDeploymentCheck,
  writeOwnedDeployment,
  type DeploymentReadScope,
} from '../../lib/deployment-session'

export function RenameDeploymentDialog({
  open,
  onOpenChange,
  deploymentId,
  canDispatch,
  reportCommandError,
  scope,
  currentName,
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
  currentName?: string
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [name, setName] = useState(currentName || '')
  const [isSubmitting, setIsSubmitting] = useState(false)
  const submitting = useRef(false)

  const trimmed = name.trim()
  const check = useDeploymentCheck(
    scope,
    deploymentLookupKey(scope, 'rename-check', deploymentId, trimmed),
    open && !!deploymentId && !!trimmed,
    async (signal) => {
      const data = await requireDeploymentData(() =>
        checkClusterNameAvailability(trimmed, signal)
      )
      if (data.name !== trimmed || typeof data.available !== 'boolean')
        throw new Error('Name check unavailable')
      return data.available
    },
    10_000
  )
  const canSubmit =
    !!deploymentId && check.ready && check.data === true && !isSubmitting

  const onSubmit = async () => {
    if (
      !open ||
      !deploymentId ||
      submitting.current ||
      !canDispatch(deploymentId) ||
      check.data !== true ||
      !check.current()
    )
      return
    submitting.current = true
    setIsSubmitting(true)
    try {
      const res = await writeOwnedDeployment(
        scope,
        () => canDispatch(deploymentId) && check.current(),
        (config) => updateDeploymentName(deploymentId, trimmed, config)
      )
      if (!canDispatch(deploymentId)) return
      if (res.success) {
        toast.success(t('Renamed successfully'))
        void queryClient.invalidateQueries({
          queryKey: deploymentListPrefix(scope.owner),
        })
        onOpenChange(false)
      } else {
        handleServerError(res, t('Rename failed'))
      }
    } catch (err) {
      reportCommandError(deploymentId, err, t('Rename failed'))
    } finally {
      submitting.current = false
      if (deploymentOwnerIsCurrent(scope.owner)) setIsSubmitting(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('Rename deployment')}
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
            {t('Rename')}
          </Button>
        </>
      }
    >
      <div className='space-y-2'>
        <div className='text-muted-foreground text-sm'>
          {t('Deployment ID')}:{' '}
          <span className='font-mono'>{deploymentId}</span>
        </div>
        <Input
          placeholder={t('Enter a new name')}
          value={name}
          onChange={(e) => setName(e.target.value)}
          autoComplete='off'
        />
        <div className='text-muted-foreground text-xs' role='status'>
          {!trimmed ? (
            t('Enter a new name')
          ) : check.pending ? (
            t('Checking name...')
          ) : check.ready ? (
            t(check.data ? 'Name is available' : 'Name is not available')
          ) : (
            <>
              {t('Not available')}{' '}
              <Button
                type='button'
                variant='outline'
                size='sm'
                onClick={check.retry}
              >
                {t('Retry')}
              </Button>
            </>
          )}
        </div>
      </div>
    </Dialog>
  )
}
