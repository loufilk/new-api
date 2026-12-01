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
import { Download, Star, Trash2 } from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'

import { downloadStudioAsset } from '../../lib/actions'
import { useStudioAssetStore } from '../../stores/asset-store'
import { useStudioCanvasStore } from '../../stores/canvas-store'
import { selectionTargets, type LibraryItem } from '../lib/library'

type BatchBarProps = {
  /** Selectable items currently listed. */
  items: LibraryItem[]
  selected: string[]
  onSelectedChange: (keys: string[]) => void
  /** What the favourite button sets: false in the favourites tab. */
  favorite: boolean
}

/** Batch download, favourite and recycle for the current selection. */
export function BatchBar(props: BatchBarProps) {
  const { t } = useTranslation()
  const selectAllId = useId()
  const [downloading, setDownloading] = useState(false)
  const targets = selectionTargets(props.items, props.selected)
  const count = targets.assets.length + targets.canvasIds.length
  const assetIds = targets.assets.map((asset) => asset.id)
  const allSelected = props.items.length > 0 && count === props.items.length

  const download = async () => {
    setDownloading(true)
    // One at a time: browsers block bursts of simultaneous downloads.
    for (const asset of targets.assets) await downloadStudioAsset(asset)
    setDownloading(false)
  }

  const setFavorite = () => {
    useStudioAssetStore.getState().setFavorite(assetIds, props.favorite)
    useStudioCanvasStore
      .getState()
      .setFavorite(targets.canvasIds, props.favorite)
    toast.success(
      props.favorite ? t('Added to favorites') : t('Removed from favorites')
    )
    props.onSelectedChange([])
  }

  const moveToTrash = () => {
    useStudioAssetStore.getState().moveToTrash(assetIds)
    useStudioCanvasStore.getState().moveToTrash(targets.canvasIds)
    toast.success(t('Moved to the recycle bin'))
    props.onSelectedChange([])
  }

  return (
    <div className='bg-muted/50 flex flex-wrap items-center gap-2 rounded-lg border p-2'>
      <Checkbox
        id={selectAllId}
        checked={allSelected}
        onCheckedChange={(checked) =>
          props.onSelectedChange(
            checked === true ? props.items.map((item) => item.key) : []
          )
        }
      />
      <Label htmlFor={selectAllId}>{t('Select all')}</Label>
      <span className='text-muted-foreground text-sm tabular-nums'>
        {t('{{count}} selected', { count })}
      </span>
      <div className='ms-auto flex flex-wrap items-center gap-2'>
        <Button
          type='button'
          variant='outline'
          size='sm'
          disabled={targets.assets.length === 0 || downloading}
          onClick={() => void download()}
        >
          <Download aria-hidden='true' />
          {t('Download')}
        </Button>
        <Button
          type='button'
          variant='outline'
          size='sm'
          disabled={count === 0}
          onClick={setFavorite}
        >
          <Star aria-hidden='true' />
          {props.favorite ? t('Add to favorites') : t('Remove from favorites')}
        </Button>
        <Button
          type='button'
          variant='outline'
          size='sm'
          disabled={count === 0}
          onClick={moveToTrash}
        >
          <Trash2 aria-hidden='true' />
          {t('Move to recycle bin')}
        </Button>
      </div>
    </div>
  )
}
