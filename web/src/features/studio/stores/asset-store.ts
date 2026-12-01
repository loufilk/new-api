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
import { nanoid } from 'nanoid'
import { create } from 'zustand'

import {
  deleteStudioBlob,
  deleteStudioRecord,
  getStudioBlob,
  listStudioRecords,
  putStudioBlob,
  putStudioRecord,
  refreshStudioStorageUsage,
  reportStudioSaveFailure,
  saveInBackground,
} from '../storage/studio-db'
import type {
  StudioAsset,
  StudioAssetOrigin,
  StudioMediaType,
  StudioRecipe,
} from '../types'

export type NewStudioAsset = {
  /** Fixed id, so saving the same result twice replaces instead of adding. */
  id?: string
  kind: StudioAsset['kind']
  mediaType: StudioMediaType
  name: string
  /** Bytes to keep in studio storage. Takes precedence over `url`. */
  blob?: Blob
  url?: string
  width?: number
  height?: number
  recipe?: StudioRecipe
  origin?: StudioAssetOrigin
}

type AssetState = {
  ownerId: number | null
  hydrated: boolean
  assets: StudioAsset[]
  hydrate: (ownerId: number) => Promise<void>
  /**
   * Rejects with a `StudioStorageError` when the bytes cannot be stored (for
   * example the cloud quota is used up); nothing is added in that case.
   */
  addAsset: (input: NewStudioAsset) => Promise<StudioAsset>
  /** Re-read the library to pick up what other devices saved. */
  refresh: () => Promise<void>
  renameAsset: (id: string, name: string) => void
  setFavorite: (ids: string[], favorite: boolean) => void
  moveToTrash: (ids: string[]) => void
  restore: (ids: string[]) => void
  deleteForever: (ids: string[]) => Promise<void>
}

const objectUrls = new Map<string, string>()

function persist(ownerId: number | null, asset: StudioAsset): void {
  if (ownerId === null) return
  saveInBackground(putStudioRecord(ownerId, 'assets', asset.id, asset))
}

export const useStudioAssetStore = create<AssetState>((set, get) => ({
  ownerId: null,
  hydrated: false,
  assets: [],

  hydrate: async (ownerId) => {
    if (get().ownerId === ownerId && get().hydrated) return
    for (const url of objectUrls.values()) URL.revokeObjectURL(url)
    objectUrls.clear()
    set({ ownerId, hydrated: false, assets: [] })
    const stored = await listStudioRecords<StudioAsset>(ownerId, 'assets')
    if (get().ownerId !== ownerId) return
    // Assets created while the read was in flight are already in state.
    const known = new Set(get().assets.map((asset) => asset.id))
    const assets = [
      ...get().assets,
      ...stored.filter((asset) => !known.has(asset.id)),
    ].sort((a, b) => b.createdAt - a.createdAt)
    set({ assets, hydrated: true })
  },

  addAsset: async (input) => {
    const ownerId = get().ownerId
    const now = Date.now()
    const id = input.id ?? nanoid()
    let source: StudioAsset['source']
    if (input.blob) {
      const blobKey = `asset:${id}`
      if (ownerId !== null) {
        await putStudioBlob(ownerId, blobKey, input.blob)
        void refreshStudioStorageUsage()
      }
      objectUrls.set(blobKey, URL.createObjectURL(input.blob))
      source = { type: 'blob', blobKey, mime: input.blob.type }
    } else {
      source = { type: 'url', url: input.url ?? '' }
    }
    const asset: StudioAsset = {
      id,
      kind: input.kind,
      mediaType: input.mediaType,
      name: input.name,
      source,
      width: input.width,
      height: input.height,
      size: input.blob?.size,
      recipe: input.recipe,
      origin: input.origin,
      favorite: false,
      createdAt: now,
      updatedAt: now,
    }
    // The account may have changed while the blob was being written.
    if (get().ownerId !== ownerId) return asset
    set({
      assets: [asset, ...get().assets.filter((item) => item.id !== id)],
    })
    persist(ownerId, asset)
    return asset
  },

  refresh: async () => {
    const ownerId = get().ownerId
    if (ownerId === null || !get().hydrated) return
    const stored = await listStudioRecords<StudioAsset>(ownerId, 'assets')
    if (get().ownerId !== ownerId) return
    // Other devices only add or change records; local additions whose
    // write is still in flight are kept.
    const remote = new Set(stored.map((asset) => asset.id))
    const pending = get().assets.filter((asset) => !remote.has(asset.id))
    set({
      assets: [...pending, ...stored].sort((a, b) => b.createdAt - a.createdAt),
    })
  },

  renameAsset: (id, name) => {
    const trimmed = name.trim()
    if (!trimmed) return
    set({
      assets: get().assets.map((asset) => {
        if (asset.id !== id) return asset
        const next = { ...asset, name: trimmed, updatedAt: Date.now() }
        persist(get().ownerId, next)
        return next
      }),
    })
  },

  setFavorite: (ids, favorite) => {
    const targets = new Set(ids)
    set({
      assets: get().assets.map((asset) => {
        if (!targets.has(asset.id) || asset.favorite === favorite) return asset
        const next = { ...asset, favorite }
        persist(get().ownerId, next)
        return next
      }),
    })
  },

  moveToTrash: (ids) => {
    const targets = new Set(ids)
    const deletedAt = Date.now()
    set({
      assets: get().assets.map((asset) => {
        if (!targets.has(asset.id) || asset.deletedAt) return asset
        const next = { ...asset, deletedAt }
        persist(get().ownerId, next)
        return next
      }),
    })
  },

  restore: (ids) => {
    const targets = new Set(ids)
    set({
      assets: get().assets.map((asset) => {
        if (!targets.has(asset.id) || !asset.deletedAt) return asset
        const next = { ...asset, deletedAt: undefined }
        persist(get().ownerId, next)
        return next
      }),
    })
  },

  deleteForever: async (ids) => {
    const ownerId = get().ownerId
    const targets = new Set(ids)
    const removed = get().assets.filter((asset) => targets.has(asset.id))
    set({ assets: get().assets.filter((asset) => !targets.has(asset.id)) })
    if (ownerId === null) return
    for (const asset of removed) {
      if (asset.source.type !== 'blob') continue
      const url = objectUrls.get(asset.source.blobKey)
      if (url) URL.revokeObjectURL(url)
      objectUrls.delete(asset.source.blobKey)
    }
    await Promise.all(
      removed.map(async (asset) => {
        await deleteStudioRecord(ownerId, 'assets', asset.id)
        if (asset.source.type !== 'blob') return
        await deleteStudioBlob(ownerId, asset.source.blobKey)
      })
    ).catch(reportStudioSaveFailure)
    void refreshStudioStorageUsage()
  },
}))

/** A URL the browser can render. Blob assets get a cached object URL. */
export async function resolveStudioAssetUrl(
  asset: StudioAsset
): Promise<string | null> {
  if (asset.source.type === 'url') return asset.source.url || null
  const cached = objectUrls.get(asset.source.blobKey)
  if (cached) return cached
  const ownerId = useStudioAssetStore.getState().ownerId
  if (ownerId === null) return null
  const blob = await getStudioBlob(ownerId, asset.source.blobKey)
  if (!blob) return null
  // A concurrent caller may have created the URL while the blob was loading.
  const raced = objectUrls.get(asset.source.blobKey)
  if (raced) return raced
  const url = URL.createObjectURL(blob)
  objectUrls.set(asset.source.blobKey, url)
  return url
}

/** The asset's bytes as a File, for reference uploads and downloads. */
export async function readStudioAssetFile(
  asset: StudioAsset
): Promise<File | null> {
  const ownerId = useStudioAssetStore.getState().ownerId
  if (asset.source.type === 'blob') {
    if (ownerId === null) return null
    const blob = await getStudioBlob(ownerId, asset.source.blobKey)
    return blob ? new File([blob], asset.name, { type: blob.type }) : null
  }
  if (!asset.source.url) return null
  try {
    const response = await fetch(asset.source.url)
    if (!response.ok) return null
    const blob = await response.blob()
    return new File([blob], asset.name, { type: blob.type })
  } catch {
    return null
  }
}

export function findStudioAsset(id: string | undefined): StudioAsset | null {
  if (!id) return null
  return (
    useStudioAssetStore.getState().assets.find((asset) => asset.id === id) ??
    null
  )
}
