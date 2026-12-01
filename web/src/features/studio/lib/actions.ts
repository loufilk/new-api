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
import { useNavigate } from '@tanstack/react-router'
import { t } from 'i18next'
import { toast } from 'sonner'

import { useStudioAssetStore, readStudioAssetFile } from '../stores/asset-store'
import { useStudioCanvasStore } from '../stores/canvas-store'
import { createDraftFile, useStudioDraftStore } from '../stores/draft-store'
import type { StudioAsset, StudioCanvasNode, StudioRecipe } from '../types'

const EXTENSIONS: Record<string, string> = {
  'image/png': 'png',
  'image/jpeg': 'jpg',
  'image/webp': 'webp',
  'video/mp4': 'mp4',
  'video/webm': 'webm',
  'video/quicktime': 'mov',
  'audio/mpeg': 'mp3',
  'audio/wav': 'wav',
}

/** Save an asset to disk. Falls back to opening the link when it is not readable. */
export async function downloadStudioAsset(asset: StudioAsset): Promise<void> {
  const file = await readStudioAssetFile(asset)
  if (!file) {
    if (asset.source.type === 'url' && asset.source.url) {
      window.open(asset.source.url, '_blank', 'noopener,noreferrer')
      return
    }
    toast.error(t('Download failed'))
    return
  }
  const extension = EXTENSIONS[file.type.split(';', 1)[0]]
  const base = asset.name.replaceAll(/[\\/:*?"<>|]/g, '_') || 'asset'
  const name =
    extension && !base.toLowerCase().endsWith(`.${extension}`)
      ? `${base}.${extension}`
      : base
  const url = URL.createObjectURL(file)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = name
  document.body.appendChild(anchor)
  anchor.click()
  anchor.remove()
  URL.revokeObjectURL(url)
}

export function canvasNodeFromAsset(
  asset: StudioAsset,
  position: { x: number; y: number }
): StudioCanvasNode | null {
  if (asset.mediaType === 'audio') return null
  return {
    id: crypto.randomUUID(),
    type: asset.mediaType,
    position,
    data: {
      kind: asset.mediaType,
      title: asset.name,
      text: asset.recipe?.prompt ?? '',
      model: '',
      ratio: asset.mediaType === 'video' ? '16:9' : 'auto',
      resolution: asset.mediaType === 'video' ? '720p' : '1k',
      duration: 5,
      audio: false,
      assetId: asset.id,
    },
  }
}

/** Cross-page actions shared by result cards, templates and the asset library. */
export function useStudioActions() {
  const navigate = useNavigate()

  /** "做同款": load the recipe into its editor and let the user confirm. */
  const remake = (recipe: StudioRecipe) => {
    useStudioDraftStore.getState().applyRecipe(recipe)
    toast.info(t('Prompt and settings are loaded. Review them, then generate.'))
    void navigate({
      to: recipe.kind === 'video' ? '/studio/video' : '/studio/image',
    })
  }

  const attach = async (asset: StudioAsset) => {
    const file = await readStudioAssetFile(asset)
    if (!file) toast.error(t('This asset can no longer be read.'))
    return file ? createDraftFile(file, asset.id) : null
  }

  const editImage = async (asset: StudioAsset) => {
    const item = await attach(asset)
    if (!item) return
    useStudioDraftStore.getState().setImage({ tab: 'edit', editSource: item })
    void navigate({ to: '/studio/image' })
  }

  const toVideo = async (asset: StudioAsset) => {
    const item = await attach(asset)
    if (!item) return
    useStudioDraftStore
      .getState()
      .setVideo({ tab: 'image', references: [item] })
    void navigate({ to: '/studio/video' })
  }

  /** Put the asset on a new canvas and open it. */
  const toCanvas = (asset: StudioAsset) => {
    const node = canvasNodeFromAsset(asset, { x: 0, y: 0 })
    if (!node) return
    const canvas = useStudioCanvasStore.getState().createCanvas({
      name: asset.name,
      document: { nodes: [node], edges: [] },
    })
    void navigate({
      to: '/studio/canvas/$canvasId',
      params: { canvasId: canvas.id },
    })
  }

  const openCanvas = (canvasId: string) => {
    void navigate({ to: '/studio/canvas/$canvasId', params: { canvasId } })
  }

  return { remake, editImage, toVideo, toCanvas, openCanvas }
}

export function toggleStudioFavorite(asset: StudioAsset): void {
  useStudioAssetStore.getState().setFavorite([asset.id], !asset.favorite)
}
