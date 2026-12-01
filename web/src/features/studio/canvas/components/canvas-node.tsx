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
import type { NodeProps } from '@xyflow/react'
import { Image as ImageIcon, Type, Video } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import {
  Node,
  NodeContent,
  NodeHeader,
  NodeTitle,
} from '@/components/ai-elements/node'
import { Progress } from '@/components/ui/progress'
import { Spinner } from '@/components/ui/spinner'
import { cn } from '@/lib/utils'

import { AssetMedia } from '../../components/asset-media'
import { STUDIO_TASK_STATUS_LABELS } from '../../lib/task-status'
import { useStudioAssetStore } from '../../stores/asset-store'
import { isStudioTaskActive, useStudioTaskStore } from '../../stores/task-store'
import type { StudioTask } from '../../types'
import type { CanvasFlowNode } from '../lib/document'

const KIND_ICONS = { text: Type, image: ImageIcon, video: Video }

function NodeTaskOverlay(props: { task: StudioTask }) {
  const { t } = useTranslation()
  return (
    <div
      role='status'
      className='bg-background/80 absolute inset-0 flex flex-col items-center justify-center gap-2 p-3 text-sm'
    >
      <Spinner aria-hidden='true' />
      <span>{t(STUDIO_TASK_STATUS_LABELS[props.task.status])}</span>
      {props.task.progress ? (
        <Progress value={props.task.progress} aria-label={t('Progress')} />
      ) : null}
    </div>
  )
}

/** Text, image and video nodes share one card; media kinds add a preview. */
export function CanvasNode(props: NodeProps<CanvasFlowNode>) {
  const { t } = useTranslation()
  const data = props.data
  const asset = useStudioAssetStore((state) =>
    state.assets.find((item) => item.id === data.assetId)
  )
  const task = useStudioTaskStore((state) =>
    state.tasks.find((item) => item.id === data.taskId)
  )
  const Icon = KIND_ICONS[data.kind]
  const active = task ? isStudioTaskActive(task) : false

  return (
    <Node
      handles={{ target: true, source: true }}
      className={cn('w-60', props.selected && 'ring-primary ring-2')}
    >
      <NodeHeader>
        <NodeTitle className='flex min-w-0 items-center gap-1.5 text-sm'>
          <Icon className='size-4 shrink-0' aria-hidden='true' />
          <span className='truncate'>{data.title}</span>
        </NodeTitle>
      </NodeHeader>
      <NodeContent className='flex flex-col gap-2'>
        {data.kind === 'text' ? null : (
          <div className='bg-muted relative aspect-video overflow-hidden rounded-sm'>
            {asset ? (
              // `nodrag` keeps the video controls usable inside a draggable node.
              <div
                className={cn('size-full', data.kind === 'video' && 'nodrag')}
              >
                <AssetMedia
                  asset={asset}
                  fit='contain'
                  controls={asset.mediaType === 'video'}
                />
              </div>
            ) : (
              <div className='text-muted-foreground flex size-full items-center justify-center'>
                <Icon className='size-6' aria-hidden='true' />
              </div>
            )}
            {task && active ? <NodeTaskOverlay task={task} /> : null}
          </div>
        )}
        <p
          className={cn(
            'line-clamp-4 text-sm break-words whitespace-pre-wrap',
            !data.text && 'text-muted-foreground'
          )}
        >
          {data.text ||
            (data.kind === 'text' ? t('Empty text') : t('No prompt'))}
        </p>
        {task?.status === 'failed' ? (
          <p role='alert' className='text-destructive text-xs break-words'>
            {t(STUDIO_TASK_STATUS_LABELS[task.status])}
            {task.error ? `: ${t(task.error)}` : ''}
          </p>
        ) : null}
      </NodeContent>
    </Node>
  )
}
