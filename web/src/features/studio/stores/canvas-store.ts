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
  deleteStudioRecord,
  listStudioRecords,
  putStudioRecord,
  reportStudioSaveFailure,
  saveInBackground,
} from '../storage/studio-db'
import type { StudioCanvas, StudioCanvasDocument } from '../types'

type CanvasState = {
  ownerId: number | null
  hydrated: boolean
  canvases: StudioCanvas[]
  hydrate: (ownerId: number) => Promise<void>
  createCanvas: (input: {
    name: string
    document?: StudioCanvasDocument
    templateId?: string
  }) => StudioCanvas
  saveDocument: (
    id: string,
    document: StudioCanvasDocument,
    coverAssetId?: string
  ) => Promise<void>
  renameCanvas: (id: string, name: string) => void
  duplicateCanvas: (id: string, name: string) => StudioCanvas | null
  setFavorite: (ids: string[], favorite: boolean) => void
  moveToTrash: (ids: string[]) => void
  restore: (ids: string[]) => void
  deleteForever: (ids: string[]) => Promise<void>
}

const EMPTY_DOCUMENT: StudioCanvasDocument = { nodes: [], edges: [] }

function persist(ownerId: number | null, canvas: StudioCanvas): Promise<void> {
  if (ownerId === null) return Promise.resolve()
  return putStudioRecord(ownerId, 'canvases', canvas.id, canvas)
}

export const useStudioCanvasStore = create<CanvasState>((set, get) => {
  const patch = (
    ids: string[],
    change: (canvas: StudioCanvas) => StudioCanvas | null
  ) => {
    const targets = new Set(ids)
    set({
      canvases: get().canvases.map((canvas) => {
        if (!targets.has(canvas.id)) return canvas
        const next = change(canvas)
        if (!next) return canvas
        saveInBackground(persist(get().ownerId, next))
        return next
      }),
    })
  }

  return {
    ownerId: null,
    hydrated: false,
    canvases: [],

    hydrate: async (ownerId) => {
      if (get().ownerId === ownerId && get().hydrated) return
      set({ ownerId, hydrated: false, canvases: [] })
      const stored = await listStudioRecords<StudioCanvas>(ownerId, 'canvases')
      if (get().ownerId !== ownerId) return
      const known = new Set(get().canvases.map((canvas) => canvas.id))
      const canvases = [
        ...get().canvases,
        ...stored.filter((canvas) => !known.has(canvas.id)),
      ].sort((a, b) => b.updatedAt - a.updatedAt)
      set({ canvases, hydrated: true })
    },

    createCanvas: (input) => {
      const now = Date.now()
      const canvas: StudioCanvas = {
        id: nanoid(),
        name: input.name,
        document: input.document ?? EMPTY_DOCUMENT,
        templateId: input.templateId,
        favorite: false,
        createdAt: now,
        updatedAt: now,
      }
      set({ canvases: [canvas, ...get().canvases] })
      saveInBackground(persist(get().ownerId, canvas))
      return canvas
    },

    saveDocument: async (id, document, coverAssetId) => {
      const current = get().canvases.find((canvas) => canvas.id === id)
      if (!current) return
      const next: StudioCanvas = {
        ...current,
        document,
        coverAssetId: coverAssetId ?? current.coverAssetId,
        updatedAt: Date.now(),
      }
      set({
        canvases: get().canvases.map((canvas) =>
          canvas.id === id ? next : canvas
        ),
      })
      await persist(get().ownerId, next)
    },

    renameCanvas: (id, name) => {
      const trimmed = name.trim()
      if (!trimmed) return
      patch([id], (canvas) => ({
        ...canvas,
        name: trimmed,
        updatedAt: Date.now(),
      }))
    },

    duplicateCanvas: (id, name) => {
      const source = get().canvases.find((canvas) => canvas.id === id)
      if (!source) return null
      const now = Date.now()
      const copy: StudioCanvas = {
        ...source,
        id: nanoid(),
        name,
        favorite: false,
        deletedAt: undefined,
        createdAt: now,
        updatedAt: now,
      }
      set({ canvases: [copy, ...get().canvases] })
      saveInBackground(persist(get().ownerId, copy))
      return copy
    },

    setFavorite: (ids, favorite) =>
      patch(ids, (canvas) =>
        canvas.favorite === favorite ? null : { ...canvas, favorite }
      ),

    moveToTrash: (ids) => {
      const deletedAt = Date.now()
      patch(ids, (canvas) =>
        canvas.deletedAt ? null : { ...canvas, deletedAt }
      )
    },

    restore: (ids) =>
      patch(ids, (canvas) =>
        canvas.deletedAt ? { ...canvas, deletedAt: undefined } : null
      ),

    deleteForever: async (ids) => {
      const ownerId = get().ownerId
      const targets = new Set(ids)
      set({
        canvases: get().canvases.filter((canvas) => !targets.has(canvas.id)),
      })
      if (ownerId === null) return
      await Promise.all(
        ids.map((id) => deleteStudioRecord(ownerId, 'canvases', id))
      ).catch(reportStudioSaveFailure)
    },
  }
})
