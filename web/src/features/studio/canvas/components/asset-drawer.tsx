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
import { X } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { Button } from '@/components/ui/button'

import { AssetMedia } from '../../components/asset-media'
import { ChoiceChips } from '../../components/choice-chips'
import { useStudioAssetStore } from '../../stores/asset-store'
import type { StudioAsset } from '../../types'
import { CANVAS_ASSET_MIME } from '../lib/document'

type AssetFilter = 'all' | StudioAsset['kind']

type CanvasAssetDrawerProps = {
  /** Click or keyboard fallback for dragging. */
  onAdd: (asset: StudioAsset) => void
  onClose: () => void
}

/**
 * Works and materials that can be dragged onto the canvas. It sits beside
 * the canvas instead of in a modal sheet, which would cover the drop target.
 */
export function CanvasAssetDrawer(props: CanvasAssetDrawerProps) {
  const { t } = useTranslation()
  const assets = useStudioAssetStore((state) => state.assets)
  const [filter, setFilter] = useState<AssetFilter>('all')
  const choices = assets.filter(
    (asset) =>
      !asset.deletedAt &&
      asset.mediaType !== 'audio' &&
      (filter === 'all' || asset.kind === filter)
  )

  return (
    <section
      aria-label={t('Assets')}
      className='bg-background flex w-56 shrink-0 flex-col gap-2 border-e p-2'
    >
      <div className='flex items-center justify-between gap-2'>
        <h2 className='text-sm font-medium'>{t('Assets')}</h2>
        <Button
          variant='ghost'
          size='icon-sm'
          aria-label={t('Close')}
          onClick={props.onClose}
        >
          <X aria-hidden='true' />
        </Button>
      </div>
      <ChoiceChips
        label={t('Filter assets')}
        value={filter}
        onChange={setFilter}
        options={[
          { value: 'all', label: t('All') },
          { value: 'work', label: t('Works') },
          { value: 'material', label: t('Materials') },
        ]}
      />
      <p className='text-muted-foreground text-xs'>
        {t('Drag an asset onto the canvas, or click it to add it.')}
      </p>
      {choices.length === 0 ? (
        <EmptyState
          title={t('No assets yet')}
          description={t('Generated works and uploaded materials appear here.')}
          className='min-h-40'
        />
      ) : (
        <ul className='grid min-h-0 flex-1 auto-rows-min grid-cols-2 gap-2 overflow-y-auto'>
          {choices.map((asset) => (
            <li key={asset.id}>
              <button
                type='button'
                draggable
                aria-label={t('Add {{name}} to the canvas', {
                  name: asset.name,
                })}
                title={asset.name}
                className='focus-visible:ring-ring block aspect-square w-full cursor-grab overflow-hidden rounded-md border outline-none focus-visible:ring-2'
                onDragStart={(event) => {
                  event.dataTransfer.setData(CANVAS_ASSET_MIME, asset.id)
                  event.dataTransfer.effectAllowed = 'copy'
                }}
                onClick={() => props.onAdd(asset)}
              >
                <AssetMedia asset={asset} className='pointer-events-none' />
              </button>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
