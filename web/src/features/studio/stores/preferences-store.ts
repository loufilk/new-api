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

/** The part of the preferences that follows the account across devices. */
type StoredPreferences = {
  favoriteModels: string[]
  favoriteTemplates: string[]
  /** The first-visit welcome dialog was shown; never open it by itself again. */
  welcomeSeen: boolean
  dismissedAnnouncements: string[]
}

type PreferencesState = StoredPreferences & {
  ownerId: number | null
  /**
   * The values are the account's, not just this browser's cache. With cloud
   * storage that is true once `sync` has read the server copy; with local
   * storage it is true right after `load`.
   */
  synced: boolean
  /**
   * The user left the studio on purpose. Leaving does not touch the main-site
   * session, so this is a navigation preference and not an access control.
   * It is a choice of this browser, kept apart from the account's preferences.
   */
  signedOut: boolean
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

/** Id of the single record in the `preferences` collection. */
const REMOTE_RECORD_ID = 'studio'

function storageKey(ownerId: number): string {
  return `studio-preferences:v1:user:${ownerId}`
}

function signedOutKey(ownerId: number): string {
  return `studio-signed-out:v1:user:${ownerId}`
}

function stringList(value: unknown): string[] {
  if (!Array.isArray(value)) return []
  return value.filter((item): item is string => typeof item === 'string')
}

/**
 * The stored preferences found in a value: a cached or server copy, or the
 * store's own state. Anything else the value carries is left out.
 */
function storedPreferences(value: unknown): StoredPreferences {
  const parsed = (value && typeof value === 'object' ? value : {}) as Partial<
    Record<keyof StoredPreferences, unknown>
  >
  return {
    favoriteModels: stringList(parsed.favoriteModels),
    favoriteTemplates: stringList(parsed.favoriteTemplates),
    welcomeSeen: parsed.welcomeSeen === true,
    dismissedAnnouncements: stringList(parsed.dismissedAnnouncements),
  }
}

export function readStudioPreferences(ownerId: number): StoredPreferences {
  try {
    const raw = localStorage.getItem(storageKey(ownerId))
    return storedPreferences(raw ? JSON.parse(raw) : null)
  } catch {
    return storedPreferences(null)
  }
}

function readSignedOut(ownerId: number): boolean {
  try {
    return localStorage.getItem(signedOutKey(ownerId)) === '1'
  } catch {
    return false
  }
}

export const useStudioPreferencesStore = create<PreferencesState>(
  (set, get) => {
    /** Write the current preferences to the cache and, if asked, the account. */
    const save = (upload: boolean) => {
      const state = get()
      if (state.ownerId === null) return
      const stored = storedPreferences(state)
      try {
        localStorage.setItem(storageKey(state.ownerId), JSON.stringify(stored))
      } catch {
        // Storage is full or blocked: the preference lasts for this tab only.
      }
      if (!upload) return
      saveInBackground(
        putStudioRecord(state.ownerId, 'preferences', REMOTE_RECORD_ID, {
          id: REMOTE_RECORD_ID,
          ...stored,
        })
      )
    }

    const update = (change: Partial<StoredPreferences>) => {
      set(change)
      // Before the server copy is known, uploading could replace it with this
      // browser's stale cache.
      save(get().synced && getStudioStorageMode() === 'remote')
    }

    return {
      ...storedPreferences(null),
      ownerId: null,
      synced: false,
      signedOut: false,

      load: (ownerId) => {
        const storage = useStudioStorageStore.getState()
        set({
          ...readStudioPreferences(ownerId),
          signedOut: readSignedOut(ownerId),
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
          save(true)
          return
        }
        const remote = storedPreferences(record)
        // The welcome dialog opens once per account, so "seen" on either side
        // is final.
        const welcomeSeen = remote.welcomeSeen || get().welcomeSeen
        set({ ...remote, welcomeSeen, synced: true })
        save(welcomeSeen !== remote.welcomeSeen)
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

      setSignedOut: (signedOut) => {
        set({ signedOut })
        const ownerId = get().ownerId
        if (ownerId === null) return
        try {
          if (signedOut) localStorage.setItem(signedOutKey(ownerId), '1')
          else localStorage.removeItem(signedOutKey(ownerId))
        } catch {
          // Storage is blocked: the choice lasts for this tab only.
        }
      },
    }
  }
)
