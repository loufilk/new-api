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
import { Loader2 } from 'lucide-react'
import { useRef, useState, useEffect, useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { fetchUpstreamModels, updateChannel } from '../../api'
import {
  channelsQueryKeys,
  normalizeModelName,
  parseModelsString,
} from '../../lib'
import { isBuiltinChannelModelFetchable } from '../../lib/model-discovery-capability'
import { useChannels } from '../channels-provider'
import { UpstreamModelSelection } from '../upstream-model-selection'
import { useDialogRequestOwner } from './use-dialog-request-owner'

function normalizeModelNameList(models: readonly string[]): string[] {
  return [...new Set(models.map((m) => normalizeModelName(m)).filter(Boolean))]
}

type FetchModelsDialogBaseProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  redirectModels?: string[]
  redirectSourceModels?: string[]
  customFetcher?: () => Promise<string[]>
  channelName?: string | null
}

type FetchModelsDialogProps = FetchModelsDialogBaseProps &
  (
    | {
        onModelsSelected: (models: string[]) => void
        existingModelsOverride: string[]
      }
    | {
        onModelsSelected?: undefined
        existingModelsOverride?: undefined
      }
  )

export function FetchModelsDialog({
  open,
  onOpenChange,
  onModelsSelected,
  redirectModels = [],
  redirectSourceModels = [],
  customFetcher,
  existingModelsOverride,
  channelName,
}: FetchModelsDialogProps) {
  const { t } = useTranslation()
  const { currentRow } = useChannels()
  const activeChannel = customFetcher ? null : currentRow
  const queryClient = useQueryClient()
  const [fetcherSource, setFetcherSource] = useState({
    fetcher: customFetcher,
    revision: 0,
  })
  if (fetcherSource.fetcher !== customFetcher) {
    setFetcherSource({
      fetcher: customFetcher,
      revision: fetcherSource.revision + 1,
    })
  }
  const {
    scope: fetchScope,
    generation,
    captureOwner,
    isCurrent,
    invalidate,
  } = useDialogRequestOwner(
    open,
    `${activeChannel?.id ?? 'custom'}:${fetcherSource.revision}`
  )
  const readSequence = useRef(0)
  const modelsQueryKey = [
    'channel-upstream-models',
    fetchScope,
    activeChannel?.id,
    generation,
  ]
  const isFetching = useIsFetching({ queryKey: modelsQueryKey }) > 0
  const [isSaving, setIsSaving] = useState(false)
  const [fetchedModels, setFetchedModels] = useState<string[]>([])
  const [candidateModels, setCandidateModels] = useState<string[]>([])
  const [selectedModels, setSelectedModels] = useState<string[]>([])
  const [visibleGeneration, setVisibleGeneration] = useState(generation)
  if (visibleGeneration !== generation) {
    setVisibleGeneration(generation)
    setFetchedModels([])
    setCandidateModels([])
    setSelectedModels([])
    setIsSaving(false)
  }

  // Parse existing models
  const existingModels = useMemo(
    () =>
      existingModelsOverride ?? parseModelsString(activeChannel?.models || ''),
    [existingModelsOverride, activeChannel?.models]
  )

  const fetchedModelSet = new Set(normalizeModelNameList(fetchedModels))
  const redirectSourceSet = new Set(
    normalizeModelNameList(redirectSourceModels)
  )
  const hasUnlistedModels = normalizeModelNameList([
    ...candidateModels,
    ...selectedModels,
  ]).some(
    (model) => !fetchedModelSet.has(model) && !redirectSourceSet.has(model)
  )

  const handleFetchModels = () => {
    const owner = captureOwner()
    if (!owner || (!activeChannel && !customFetcher)) return
    const sequence = ++readSequence.current
    return queryClient
      .fetchQuery({
        queryKey: modelsQueryKey,
        queryFn: async () => {
          if (customFetcher) return customFetcher()
          if (!activeChannel) return []
          if (
            activeChannel.type === 45 &&
            !isBuiltinChannelModelFetchable(activeChannel)
          ) {
            throw new Error(
              t('This channel type does not support fetching models')
            )
          }
          const response = requireServerSuccess(
            await fetchUpstreamModels(activeChannel.id)
          )
          return Array.isArray(response.data) ? response.data : []
        },
        staleTime: 0,
        retry: false,
        meta: { errorToast: false },
      })
      .then((list) => {
        if (!isCurrent(owner) || sequence !== readSequence.current) return
        setFetchedModels(list)
        setCandidateModels(existingModels)
        setSelectedModels(existingModels)
        toast.success(t('Fetched {{count}} models', { count: list.length }))
      })
      .catch((error: unknown) => {
        if (!isCurrent(owner) || sequence !== readSequence.current) return
        handleServerError(error, t('Failed to fetch models'))
        setFetchedModels([])
      })
  }

  useEffect(() => {
    if (open && (activeChannel || customFetcher)) {
      handleFetchModels()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, activeChannel?.id, customFetcher])

  const handleSave = async () => {
    const owner = captureOwner()
    if (!owner) return
    // If onModelsSelected callback is provided, use it (form filling mode)
    if (onModelsSelected) {
      onModelsSelected(selectedModels)
      toast.success(t('Models filled to form'))
      invalidate()
      onOpenChange(false)
      return
    }

    // Otherwise, directly save to API (standalone mode)
    if (!activeChannel) return
    setIsSaving(true)
    try {
      const modelsString = selectedModels.join(',')
      const response = await updateChannel(activeChannel.id, {
        models: modelsString,
      })
      if (!isCurrent(owner)) return
      if (response.success) {
        toast.success(t('Models updated successfully'))
        queryClient.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
        invalidate()
        onOpenChange(false)
      } else {
        handleServerError(response, t('Failed to update models'))
      }
    } catch (error: unknown) {
      if (isCurrent(owner)) {
        handleServerError(error, t('Failed to update models'))
      }
    } finally {
      if (isCurrent(owner)) setIsSaving(false)
    }
  }

  const handleClose = () => {
    invalidate()
    setFetchedModels([])
    setCandidateModels([])
    setSelectedModels([])
    onOpenChange(false)
  }

  const showFooterActions =
    !!(activeChannel || customFetcher) &&
    !isFetching &&
    (fetchedModels.length > 0 || hasUnlistedModels)

  let dialogDescription: ReactNode = t('Fetch available models from upstream')
  if (activeChannel) {
    dialogDescription = (
      <>
        {t('Channel:')} <strong>{activeChannel.name}</strong>
      </>
    )
  } else if (channelName) {
    dialogDescription = (
      <>
        {t('Channel:')} <strong>{channelName}</strong>
      </>
    )
  }

  let dialogBody: ReactNode
  if (!activeChannel && !customFetcher) {
    dialogBody = (
      <div className='text-muted-foreground py-8 text-center'>
        {t('No channel selected')}
      </div>
    )
  } else if (isFetching) {
    dialogBody = (
      <div className='flex items-center justify-center py-12'>
        <Loader2 className='text-muted-foreground h-8 w-8 animate-spin' />
      </div>
    )
  } else if (fetchedModels.length === 0 && !hasUnlistedModels) {
    dialogBody = (
      <div className='text-muted-foreground py-8 text-center'>
        <p>{t('No models fetched yet.')}</p>
        <Button
          className='mt-4'
          onClick={handleFetchModels}
          disabled={isFetching}
        >
          {t('Fetch Models')}
        </Button>
      </div>
    )
  } else {
    dialogBody = (
      <UpstreamModelSelection
        models={fetchedModels}
        selected={selectedModels}
        onChange={setSelectedModels}
        existingModels={existingModels}
        redirectModels={redirectModels}
        redirectSourceModels={redirectSourceModels}
      />
    )
  }

  return (
    <Dialog
      open={open}
      onOpenChange={handleClose}
      title={t('Fetch Models')}
      description={dialogDescription}
      contentClassName='max-w-3xl'
      contentHeight='auto'
      bodyClassName='space-y-4'
      footer={
        showFooterActions ? (
          <>
            <Button variant='outline' onClick={handleClose} disabled={isSaving}>
              {t('Cancel')}
            </Button>
            <Button onClick={handleSave} disabled={isSaving}>
              {isSaving && <Loader2 className='mr-2 h-4 w-4 animate-spin' />}
              {isSaving ? t('Saving...') : t('Save Models')}
            </Button>
          </>
        ) : null
      }
    >
      {dialogBody}
    </Dialog>
  )
}
