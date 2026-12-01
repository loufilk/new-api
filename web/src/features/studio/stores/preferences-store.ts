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
import { create } from 'zustand'

import {
  getStudioStorageMode,
  listStudioRecords,
  putStudioRecord,
  saveInBackground,
  useStudioStorageStore,
} from '../storage/studio-db'

type StoredPreferences = {
  favoriteModels: string[]
  favoriteTemplates: string[]
  /** The first-visit welcome dialog was shown; never open it by itself again. */
  welcomeSeen: boolean
  dismissedAnnouncements: string[]
  /**
   * The user left the studio on purpose. Leaving does not touch the main-site
   * session, so this is a navigation preference and not an access control.
   * It is a per-browser choice: it is never sent to cloud storage.
   */
  signedOut: boolean
}

type PreferencesState = StoredPreferences & {
  ownerId: number | null
  /**
   * The values are the account's, not just this browser's cache. With cloud
   * storage that is true once `sync` has read the server copy; with local
   * storage it is true right after `load`.
   */
  synced: boolean
  /** Read this browser's cache, so the first paint needs no request. */
  load: (ownerId: number) => void
  /**
   * With cloud storage: merge in the account's server copy, which wins over
   * the cache. Rejects when the server cannot be read; `synced` stays false.
   */
  sync: () => Promise<void>
  toggleFavoriteModel: (model: string) => void
  setFavoriteTemplates: (ids: string[], favorite: boolean) => void
  markWelcomeSeen: () => void
  dismissAnnouncement: (id: string) => void
  setSignedOut: (signedOut: boolean) => void
}

const DEFAULTS: StoredPreferences = {
  favoriteModels: [],
  favoriteTemplates: [],
  welcomeSeen: false,
  dismissedAnnouncements: [],
  signedOut: false,
}

/** Id of the single record in the `preferences` collection. */
const REMOTE_RECORD_ID = 'studio'

function storageKey(ownerId: number): string {
  return `studio-preferences:v1:user:${ownerId}`
}

function stringList(value: unknown): string[] {
  if (!Array.isArray(value)) return []
  return value.filter((item): item is string => typeof item === 'string')
}

function parsePreferences(value: unknown): StoredPreferences {
  if (!value || typeof value !== 'object') return DEFAULTS
  const parsed = value as Partial<Record<keyof StoredPreferences, unknown>>
  return {
    favoriteModels: stringList(parsed.favoriteModels),
    favoriteTemplates: stringList(parsed.favoriteTemplates),
    welcomeSeen: parsed.welcomeSeen === true,
    dismissedAnnouncements: stringList(parsed.dismissedAnnouncements),
    signedOut: parsed.signedOut === true,
  }
}

export function readStudioPreferences(ownerId: number): StoredPreferences {
  try {
    const raw = localStorage.getItem(storageKey(ownerId))
    return raw ? parsePreferences(JSON.parse(raw)) : DEFAULTS
  } catch {
    return DEFAULTS
  }
}

function cachePreferences(ownerId: number, state: StoredPreferences): void {
  const stored: StoredPreferences = {
    favoriteModels: state.favoriteModels,
    favoriteTemplates: state.favoriteTemplates,
    welcomeSeen: state.welcomeSeen,
    dismissedAnnouncements: state.dismissedAnnouncements,
    signedOut: state.signedOut,
  }
  try {
    localStorage.setItem(storageKey(ownerId), JSON.stringify(stored))
  } catch {
    // Storage is full or blocked: the preference lasts for this tab only.
  }
}

function uploadPreferences(ownerId: number, state: StoredPreferences): void {
  saveInBackground(
    putStudioRecord(ownerId, 'preferences', REMOTE_RECORD_ID, {
      id: REMOTE_RECORD_ID,
      favoriteModels: state.favoriteModels,
      favoriteTemplates: state.favoriteTemplates,
      welcomeSeen: state.welcomeSeen,
      dismissedAnnouncements: state.dismissedAnnouncements,
    })
  )
}

export const useStudioPreferencesStore = create<PreferencesState>(
  (set, get) => {
    const update = (change: Partial<StoredPreferences>) => {
      set(change)
      const state = get()
      if (state.ownerId === null) return
      cachePreferences(state.ownerId, state)
      // Before the server copy is known, uploading could replace it with this
      // browser's stale cache.
      const shared = Object.keys(change).some((key) => key !== 'signedOut')
      if (shared && state.synced && getStudioStorageMode() === 'remote') {
        uploadPreferences(state.ownerId, state)
      }
    }

    return {
      ...DEFAULTS,
      ownerId: null,
      synced: false,

      load: (ownerId) => {
        const storage = useStudioStorageStore.getState()
        set({
          ...readStudioPreferences(ownerId),
          ownerId,
          synced: storage.mode === 'local' && !storage.deciding,
        })
      },

      sync: async () => {
        const ownerId = get().ownerId
        if (ownerId === null) return
        if (getStudioStorageMode() === 'local') {
          set({ synced: true })
          return
        }
        const records = await listStudioRecords<{ id?: unknown }>(
          ownerId,
          'preferences'
        )
        if (get().ownerId !== ownerId) return
        const record = records.find((item) => item.id === REMOTE_RECORD_ID)
        if (!record) {
          // First use of cloud storage: this browser's values become the
          // account's.
          set({ synced: true })
          uploadPreferences(ownerId, get())
          return
        }
        const remote = parsePreferences(record)
        const local = get()
        // The welcome dialog opens once per account, so "seen" on either side
        // is final.
        const welcomeSeen = remote.welcomeSeen || local.welcomeSeen
        set({
          ...remote,
          welcomeSeen,
          signedOut: local.signedOut,
          synced: true,
        })
        cachePreferences(ownerId, get())
        if (welcomeSeen !== remote.welcomeSeen) {
          uploadPreferences(ownerId, get())
        }
      },

      toggleFavoriteModel: (model) => {
        const current = get().favoriteModels
        update({
          favoriteModels: current.includes(model)
            ? current.filter((item) => item !== model)
            : [...current, model],
        })
      },

      setFavoriteTemplates: (ids, favorite) => {
        const targets = new Set(ids)
        const kept = get().favoriteTemplates.filter((id) => !targets.has(id))
        update({ favoriteTemplates: favorite ? [...kept, ...ids] : kept })
      },

      markWelcomeSeen: () => update({ welcomeSeen: true }),

      dismissAnnouncement: (id) => {
        if (get().dismissedAnnouncements.includes(id)) return
        update({
          dismissedAnnouncements: [...get().dismissedAnnouncements, id],
        })
      },

      setSignedOut: (signedOut) => update({ signedOut }),
    }
  }
)
