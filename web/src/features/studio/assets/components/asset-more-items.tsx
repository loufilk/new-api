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
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { DropdownMenuItem } from '@/components/ui/dropdown-menu'

import { useStudioCatalog } from '../../hooks/use-studio-catalog'
import { useStudioActions } from '../../lib/actions'
import { getVideoCapability, imageModelSupports } from '../../lib/capabilities'
import { useStudioAssetStore } from '../../stores/asset-store'
import { useStudioCanvasStore } from '../../stores/canvas-store'
import type { StudioAsset, StudioImageMode } from '../../types'

const EDIT_MODES: StudioImageMode[] = [
  'inpaint',
  'outpaint',
  'remove-background',
  'erase',
]

type AssetMoreItemsProps = {
  asset: StudioAsset
  onPreview: (asset: StudioAsset) => void
  onRename: (asset: StudioAsset) => void
}

/** Entries of an asset's "More" menu. Works get the creation shortcuts. */
export function AssetMoreItems(props: AssetMoreItemsProps) {
  const { t } = useTranslation()
  const actions = useStudioActions()
  const catalog = useStudioCatalog()
  const asset = props.asset
  const sourceCanvasId = useStudioCanvasStore((state) => {
    const source = state.canvases.find(
      (canvas) => canvas.id === asset.origin?.canvasId && !canvas.deletedAt
    )
    return source?.id
  })
  const isWorkImage = asset.kind === 'work' && asset.mediaType === 'image'
  const canEdit =
    isWorkImage &&
    catalog.imageModels.some((model) =>
      EDIT_MODES.some((mode) => imageModelSupports(model.name, mode))
    )
  const canMakeVideo =
    isWorkImage &&
    catalog.videoModels.some(
      (model) => getVideoCapability(model.name).maxReferenceImages > 0
    )

  return (
    <>
      <DropdownMenuItem onClick={() => props.onPreview(asset)}>
        {t('Preview')}
      </DropdownMenuItem>
      {sourceCanvasId ? (
        <DropdownMenuItem onClick={() => actions.openCanvas(sourceCanvasId)}>
          {t('Open source canvas')}
        </DropdownMenuItem>
      ) : null}
      {canEdit ? (
        <DropdownMenuItem onClick={() => void actions.editImage(asset)}>
          {t('Edit')}
        </DropdownMenuItem>
      ) : null}
      {canMakeVideo ? (
        <DropdownMenuItem onClick={() => void actions.toVideo(asset)}>
          {t('Generate video')}
        </DropdownMenuItem>
      ) : null}
      {asset.kind === 'work' && asset.mediaType !== 'audio' ? (
        <DropdownMenuItem onClick={() => actions.toCanvas(asset)}>
          {t('Put on canvas')}
        </DropdownMenuItem>
      ) : null}
      <DropdownMenuItem onClick={() => props.onRename(asset)}>
        {t('Rename')}
      </DropdownMenuItem>
      <DropdownMenuItem
        variant='destructive'
        onClick={() => {
          useStudioAssetStore.getState().moveToTrash([asset.id])
          toast.success(t('Moved to the recycle bin'))
        }}
      >
        {t('Move to recycle bin')}
      </DropdownMenuItem>
    </>
  )
}
