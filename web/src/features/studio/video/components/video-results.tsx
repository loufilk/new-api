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
import { Clapperboard } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { DropdownMenuItem } from '@/components/ui/dropdown-menu'

import { AssetCard } from '../../components/asset-card'
import { useStudioActions } from '../../lib/actions'
import { useStudioAssetStore } from '../../stores/asset-store'
import { useStudioTaskStore } from '../../stores/task-store'
import { VideoTaskRow } from './video-task-row'

/** "Tasks and results" of the video page. */
export function VideoResults() {
  const { t } = useTranslation()
  const actions = useStudioActions()
  const tasks = useStudioTaskStore((state) => state.tasks)
  const assets = useStudioAssetStore((state) => state.assets)
  const pending = tasks.filter(
    (task) =>
      task.recipe.kind === 'video' &&
      task.origin.page === 'video' &&
      (task.status === 'queued' ||
        task.status === 'running' ||
        task.status === 'failed')
  )
  const works = assets.filter(
    (asset) =>
      asset.kind === 'work' &&
      asset.mediaType === 'video' &&
      asset.origin?.page === 'video' &&
      !asset.deletedAt
  )

  return (
    <section
      aria-label={t('Tasks and results')}
      className='flex min-w-0 flex-col gap-3'
    >
      <h2 className='text-base font-semibold'>{t('Tasks and results')}</h2>
      {pending.length === 0 && works.length === 0 ? (
        <EmptyState
          icon={Clapperboard}
          bordered
          title={t('No videos yet')}
          description={t('Videos you generate on this page appear here.')}
          className='min-h-48'
        />
      ) : null}
      {pending.length > 0 ? (
        <ul className='grid gap-2 sm:grid-cols-2'>
          {pending.map((task) => (
            <VideoTaskRow key={task.id} task={task} />
          ))}
        </ul>
      ) : null}
      {works.length > 0 ? (
        <ul className='grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3'>
          {works.map((asset) => (
            <li key={asset.id} className='min-w-0'>
              <AssetCard
                asset={asset}
                subtitle={t('Completed')}
                more={
                  <DropdownMenuItem onClick={() => actions.toCanvas(asset)}>
                    {t('Add to canvas')}
                  </DropdownMenuItem>
                }
              />
            </li>
          ))}
        </ul>
      ) : null}
    </section>
  )
}
