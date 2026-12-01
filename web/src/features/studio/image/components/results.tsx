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
import { ImagePlus } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { Button } from '@/components/ui/button'
import { DropdownMenuItem } from '@/components/ui/dropdown-menu'
import { Skeleton } from '@/components/ui/skeleton'

import { AssetCard } from '../../components/asset-card'
import { AssetMedia } from '../../components/asset-media'
import { useStudioActions } from '../../lib/actions'
import { useStudioAssetStore } from '../../stores/asset-store'
import { isStudioTaskActive, useStudioTaskStore } from '../../stores/task-store'
import type { StudioAsset, StudioTask } from '../../types'
import { FailureCard } from './failure-card'

/** Starter prompts for an account without results. Values are i18n keys. */
const EXAMPLE_PROMPTS = [
  'A ceramic coffee cup on a wooden table, soft morning light, product photo',
  'A poster for a summer music festival, bold colors, flat illustration',
  'A snow-covered mountain village at dusk, cinematic, highly detailed',
]

function isImagePageTask(task: StudioTask): boolean {
  return task.recipe.kind === 'image' && task.origin.page === 'image'
}

function PendingCard(props: { task: StudioTask }) {
  const { t } = useTranslation()
  return (
    <li
      className='bg-card flex flex-col overflow-hidden rounded-lg border'
      aria-busy='true'
    >
      <Skeleton className='aspect-square w-full rounded-none' />
      <div className='flex flex-col gap-0.5 p-2'>
        <p className='truncate text-sm font-medium'>
          {props.task.status === 'queued' ? t('Queued') : t('Generating')}
        </p>
        <p className='text-muted-foreground truncate text-xs'>
          {props.task.recipe.prompt || props.task.recipe.model}
        </p>
      </div>
    </li>
  )
}

type ImageResultsProps = {
  /** Put an example prompt into the prompt box. Absent when no model can generate. */
  onExample?: (prompt: string) => void
}

/** Works made on this page, with running and failed tasks in front. */
export function ImageResults(props: ImageResultsProps) {
  const { t } = useTranslation()
  const actions = useStudioActions()
  const assets = useStudioAssetStore((state) => state.assets)
  const tasks = useStudioTaskStore((state) => state.tasks)
  const [preview, setPreview] = useState<StudioAsset | null>(null)

  const works = assets
    .filter(
      (asset) =>
        asset.kind === 'work' &&
        asset.mediaType === 'image' &&
        asset.origin?.page === 'image' &&
        !asset.deletedAt
    )
    .sort((a, b) => b.createdAt - a.createdAt)
  const pageTasks = tasks.filter(isImagePageTask)
  const active = pageTasks.filter(isStudioTaskActive)
  const failed = pageTasks.filter((task) => task.status === 'failed')

  if (works.length === 0 && active.length === 0 && failed.length === 0) {
    const onExample = props.onExample
    if (!onExample) {
      return (
        <EmptyState
          icon={ImagePlus}
          bordered
          title={t('Your images will appear here')}
        />
      )
    }
    return (
      <EmptyState
        icon={ImagePlus}
        bordered
        title={t('Your images will appear here')}
        description={t('Not sure where to start? Try one of these prompts.')}
        action={
          <ul className='flex flex-col gap-2'>
            {EXAMPLE_PROMPTS.map((prompt) => (
              <li key={prompt}>
                <Button
                  type='button'
                  variant='outline'
                  className='h-auto w-full justify-start py-2 text-start whitespace-normal'
                  onClick={() => onExample(t(prompt))}
                >
                  {t(prompt)}
                </Button>
              </li>
            ))}
          </ul>
        }
      />
    )
  }

  return (
    <section aria-label={t('Results')} className='flex flex-col gap-3'>
      <h2 className='text-base font-semibold'>{t('Results')}</h2>
      {failed.length > 0 ? (
        <ul className='grid gap-3 sm:grid-cols-2 lg:grid-cols-3'>
          {failed.map((task) => (
            <li key={task.id} className='min-w-0'>
              <FailureCard task={task} />
            </li>
          ))}
        </ul>
      ) : null}
      <ul className='grid grid-cols-2 gap-3 md:grid-cols-3 lg:grid-cols-4'>
        {active.map((task) => (
          <PendingCard key={task.id} task={task} />
        ))}
        {works.map((asset) => (
          <li key={asset.id} className='min-w-0'>
            <AssetCard
              asset={asset}
              subtitle={asset.recipe?.model}
              onOpen={setPreview}
              more={
                <>
                  <DropdownMenuItem
                    onClick={() => void actions.editImage(asset)}
                  >
                    {t('Edit')}
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={() => void actions.toVideo(asset)}>
                    {t('Generate video')}
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={() => actions.toCanvas(asset)}>
                    {t('Add to canvas')}
                  </DropdownMenuItem>
                </>
              }
            />
          </li>
        ))}
      </ul>
      <Dialog
        open={preview !== null}
        onOpenChange={(open) => {
          if (!open) setPreview(null)
        }}
        title={preview?.name ?? ''}
        description={preview?.recipe?.prompt}
        contentClassName='sm:max-w-4xl'
      >
        {preview ? (
          <AssetMedia
            asset={preview}
            fit='contain'
            className='max-h-[70vh] min-h-48'
          />
        ) : null}
      </Dialog>
    </section>
  )
}
