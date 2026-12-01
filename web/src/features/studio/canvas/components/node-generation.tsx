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
import { Sparkles } from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

import { ChoiceChips } from '../../components/choice-chips'
import { ModelPicker } from '../../components/model-picker'
import { useStudioCatalog } from '../../hooks/use-studio-catalog'
import { estimateStudioCost } from '../../lib/catalog'
import { isStudioTaskActive, useStudioTaskStore } from '../../stores/task-store'
import type {
  StudioCanvasDocument,
  StudioCanvasNode,
  StudioCanvasNodeData,
} from '../../types'
import { submitCanvasNodeTask } from '../lib/generate'
import { resolveCanvasNodeSettings } from '../lib/node-settings'
import { assembleCanvasPrompt, canvasReferenceAssetIds } from '../lib/prompt'

export type NodeGenerationProps = {
  node: StudioCanvasNode
  document: StudioCanvasDocument
  canvasId: string
  canvasName: string
  /** Each call is one undo step. */
  onChange: (patch: Partial<StudioCanvasNodeData>) => void
}

/** Model, parameters, cost and the Generate button of an image or video node. */
export function NodeGeneration(props: NodeGenerationProps) {
  const { t } = useTranslation()
  const soundId = useId()
  const catalog = useStudioCatalog()
  const data = props.node.data
  const task = useStudioTaskStore((state) =>
    state.tasks.find((item) => item.id === data.taskId)
  )
  const [submitting, setSubmitting] = useState(false)
  const models =
    data.kind === 'video' ? catalog.videoModels : catalog.imageModels

  if (catalog.isLoading) return <LoadingState className='min-h-32' />
  if (catalog.isError) {
    return (
      <ErrorState
        className='min-h-40'
        title={t('Could not load your models')}
        onRetry={() => void catalog.refetch()}
      />
    )
  }
  if (models.length === 0) {
    return (
      <p className='text-muted-foreground text-sm'>
        {data.kind === 'video'
          ? t('No video models available')
          : t('No image models available')}
      </p>
    )
  }

  const settings = resolveCanvasNodeSettings(
    data,
    models.map((model) => model.name)
  )
  const model = models.find((item) => item.name === settings.model)
  const prompt = assembleCanvasPrompt(props.document, props.node.id)
  const references = canvasReferenceAssetIds(
    props.document,
    props.node.id,
    settings.maxReferences
  )
  const cost = estimateStudioCost(model, 1)
  const missingReference = settings.needsReference && references.length === 0
  const busy = submitting || (task ? isStudioTaskActive(task) : false)

  const generate = async () => {
    if (!model) return
    setSubmitting(true)
    try {
      const result = await submitCanvasNodeTask({
        document: props.document,
        nodeId: props.node.id,
        settings,
        model,
        canvasId: props.canvasId,
        canvasName: props.canvasName,
      })
      if (!result) return
      if (result.unreadable > 0) {
        toast.warning(
          t('Some reference images could not be read and were left out.')
        )
      }
      props.onChange({
        model: settings.model,
        ratio: settings.ratio,
        resolution: settings.resolution,
        duration: settings.duration,
        audio: settings.audio,
        taskId: result.task.id,
      })
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div className='flex flex-col gap-3'>
      <div className='flex flex-col gap-1.5'>
        <span className='text-sm font-medium'>{t('Model')}</span>
        <ModelPicker
          models={models}
          value={settings.model}
          onChange={(name) => props.onChange({ model: name })}
        />
      </div>
      {settings.resolutions.length > 0 ? (
        <div className='flex flex-col gap-1.5'>
          <span className='text-sm font-medium'>{t('Output clarity')}</span>
          <ChoiceChips
            label={t('Output clarity')}
            value={settings.resolution}
            onChange={(resolution) => props.onChange({ resolution })}
            options={settings.resolutions.map((value) => ({
              value,
              label: value.toUpperCase(),
            }))}
          />
        </div>
      ) : null}
      {settings.ratios.length > 0 ? (
        <div className='flex flex-col gap-1.5'>
          <span className='text-sm font-medium'>{t('Aspect ratio')}</span>
          <ChoiceChips
            label={t('Aspect ratio')}
            value={settings.ratio}
            onChange={(ratio) => props.onChange({ ratio })}
            options={settings.ratios.map((value) => ({
              value,
              label: value === 'auto' ? t('Auto') : value,
            }))}
          />
        </div>
      ) : null}
      {settings.durations.length > 0 ? (
        <div className='flex flex-col gap-1.5'>
          <span className='text-sm font-medium'>{t('Video length')}</span>
          <ChoiceChips
            label={t('Video length')}
            value={String(settings.duration)}
            onChange={(value) => props.onChange({ duration: Number(value) })}
            options={settings.durations.map((seconds) => ({
              value: String(seconds),
              label: t('{{count}}s', { count: seconds }),
            }))}
          />
        </div>
      ) : null}
      {settings.audioSupported ? (
        <div className='flex items-center gap-2'>
          <Switch
            id={soundId}
            checked={settings.audio}
            onCheckedChange={(audio) => props.onChange({ audio })}
          />
          <Label htmlFor={soundId}>{t('Sound')}</Label>
        </div>
      ) : null}
      {references.length > 0 ? (
        <p className='text-muted-foreground text-xs'>
          {t('Reference images from connected nodes: {{count}}', {
            count: references.length,
          })}
        </p>
      ) : null}
      {missingReference ? (
        <p className='text-muted-foreground text-xs'>
          {t(
            'This model needs a reference image. Connect an image node to it.'
          )}
        </p>
      ) : null}
      <p className='text-muted-foreground text-xs'>
        {cost ? t('Estimated {{cost}}', { cost }) : t('Billed by usage')}
      </p>
      <Button
        disabled={busy || !prompt || missingReference}
        onClick={() => void generate()}
      >
        <Sparkles aria-hidden='true' />
        {busy ? t('Generating') : t('Generate')}
      </Button>
    </div>
  )
}
