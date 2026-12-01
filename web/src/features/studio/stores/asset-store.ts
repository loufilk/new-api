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
  keepUnchangedStudioRecords,
  listStudioRecords,
  mergeStudioRecords,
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

type LoadedBlob = { blob: Blob; url: string }

/** Blobs already in memory, with the object URL that renders them. */
const loadedBlobs = new Map<string, LoadedBlob>()
/** Reads in flight, so concurrent callers share one download. */
const blobLoads = new Map<string, Promise<LoadedBlob | null>>()

function loadBlob(blobKey: string): Promise<LoadedBlob | null> {
  const loaded = loadedBlobs.get(blobKey)
  if (loaded) return Promise.resolve(loaded)
  const inFlight = blobLoads.get(blobKey)
  if (inFlight) return inFlight
  const ownerId = useStudioAssetStore.getState().ownerId
  if (ownerId === null) return Promise.resolve(null)
  const load = getStudioBlob(ownerId, blobKey)
    .then((blob) => {
      if (!blob) return null
      const entry = { blob, url: URL.createObjectURL(blob) }
      loadedBlobs.set(blobKey, entry)
      return entry
    })
    .finally(() => blobLoads.delete(blobKey))
  blobLoads.set(blobKey, load)
  return load
}

export const useStudioAssetStore = create<AssetState>((set, get) => {
  const patch = (
    ids: string[],
    change: (asset: StudioAsset) => StudioAsset | null
  ) => {
    const ownerId = get().ownerId
    const targets = new Set(ids)
    set({
      assets: get().assets.map((asset) => {
        if (!targets.has(asset.id)) return asset
        const next = change(asset)
        if (!next) return asset
        if (ownerId !== null) {
          saveInBackground(putStudioRecord(ownerId, 'assets', next.id, next))
        }
        return next
      }),
    })
  }

  return {
    ownerId: null,
    hydrated: false,
    assets: [],

    hydrate: async (ownerId) => {
      if (get().ownerId === ownerId && get().hydrated) return
      for (const loaded of loadedBlobs.values()) {
        URL.revokeObjectURL(loaded.url)
      }
      loadedBlobs.clear()
      blobLoads.clear()
      set({ ownerId, hydrated: false, assets: [] })
      const stored = await listStudioRecords<StudioAsset>(ownerId, 'assets')
      if (get().ownerId !== ownerId) return
      // Assets created while the read was in flight are already in state.
      const assets = mergeStudioRecords(
        get().assets,
        stored,
        (asset) => asset.createdAt
      )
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
        loadedBlobs.set(blobKey, {
          blob: input.blob,
          url: URL.createObjectURL(input.blob),
        })
        source = { type: 'blob', blobKey }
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
      if (ownerId !== null) {
        saveInBackground(putStudioRecord(ownerId, 'assets', id, asset))
      }
      return asset
    },

    refresh: async () => {
      const ownerId = get().ownerId
      if (ownerId === null || !get().hydrated) return
      const stored = await listStudioRecords<StudioAsset>(ownerId, 'assets')
      if (get().ownerId !== ownerId) return
      // Other devices only add or change records; local additions whose
      // write is still in flight are kept.
      const assets = keepUnchangedStudioRecords(
        get().assets,
        mergeStudioRecords(stored, get().assets, (asset) => asset.createdAt)
      )
      if (assets !== get().assets) set({ assets })
    },

    renameAsset: (id, name) => {
      const trimmed = name.trim()
      if (!trimmed) return
      patch([id], (asset) => ({
        ...asset,
        name: trimmed,
        updatedAt: Date.now(),
      }))
    },

    setFavorite: (ids, favorite) =>
      patch(ids, (asset) =>
        asset.favorite === favorite ? null : { ...asset, favorite }
      ),

    moveToTrash: (ids) => {
      const deletedAt = Date.now()
      patch(ids, (asset) => (asset.deletedAt ? null : { ...asset, deletedAt }))
    },

    restore: (ids) =>
      patch(ids, (asset) =>
        asset.deletedAt ? { ...asset, deletedAt: undefined } : null
      ),

    deleteForever: async (ids) => {
      const ownerId = get().ownerId
      const targets = new Set(ids)
      const removed = get().assets.filter((asset) => targets.has(asset.id))
      set({ assets: get().assets.filter((asset) => !targets.has(asset.id)) })
      if (ownerId === null) return
      for (const asset of removed) {
        if (asset.source.type !== 'blob') continue
        const loaded = loadedBlobs.get(asset.source.blobKey)
        if (loaded) URL.revokeObjectURL(loaded.url)
        loadedBlobs.delete(asset.source.blobKey)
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
  }
})

/** A URL the browser can render for a stored blob, created once per blob. */
export async function resolveStudioBlobUrl(
  blobKey: string
): Promise<string | null> {
  return (await loadBlob(blobKey))?.url ?? null
}

/** The asset's bytes as a File, for reference uploads and downloads. */
export async function readStudioAssetFile(
  asset: StudioAsset
): Promise<File | null> {
  if (asset.source.type === 'blob') {
    const loaded = await loadBlob(asset.source.blobKey)
    if (!loaded) return null
    return new File([loaded.blob], asset.name, { type: loaded.blob.type })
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
