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
  keepUnchangedStudioRecords,
  listStudioRecords,
  mergeStudioRecords,
  putStudioRecord,
  saveInBackground,
} from '../storage/studio-db'
import type { StudioNotification } from '../types'

const MAX_NOTIFICATIONS = 100

type NotificationState = {
  ownerId: number | null
  notifications: StudioNotification[]
  hydrate: (ownerId: number) => Promise<void>
  push: (
    input: Pick<StudioNotification, 'kind' | 'title' | 'taskId'> & {
      /** Fixed id, so the same event reported twice is one notification. */
      id?: string
    }
  ) => void
  /** Re-read notifications to pick up what other devices recorded. */
  refresh: () => Promise<void>
  markAllRead: () => void
  clear: () => void
}

export const useStudioNotificationStore = create<NotificationState>(
  (set, get) => ({
    ownerId: null,
    notifications: [],

    hydrate: async (ownerId) => {
      if (get().ownerId === ownerId) return
      set({ ownerId, notifications: [] })
      const stored = await listStudioRecords<StudioNotification>(
        ownerId,
        'notifications'
      )
      if (get().ownerId !== ownerId) return
      set({
        notifications: mergeStudioRecords(
          get().notifications,
          stored,
          (item) => item.createdAt
        ),
      })
    },

    refresh: async () => {
      const ownerId = get().ownerId
      if (ownerId === null) return
      const stored = await listStudioRecords<StudioNotification>(
        ownerId,
        'notifications'
      )
      if (get().ownerId !== ownerId) return
      // Stored records win; local ones whose write is still in flight stay.
      const notifications = keepUnchangedStudioRecords(
        get().notifications,
        mergeStudioRecords(
          stored,
          get().notifications,
          (item) => item.createdAt
        ).slice(0, MAX_NOTIFICATIONS)
      )
      if (notifications !== get().notifications) set({ notifications })
    },

    push: (input) => {
      const ownerId = get().ownerId
      const notification: StudioNotification = {
        ...input,
        id: input.id ?? nanoid(),
        createdAt: Date.now(),
        read: false,
      }
      const all = [
        notification,
        ...get().notifications.filter((item) => item.id !== notification.id),
      ]
      set({ notifications: all.slice(0, MAX_NOTIFICATIONS) })
      if (ownerId === null) return
      saveInBackground(
        putStudioRecord(ownerId, 'notifications', notification.id, notification)
      )
      for (const dropped of all.slice(MAX_NOTIFICATIONS)) {
        saveInBackground(
          deleteStudioRecord(ownerId, 'notifications', dropped.id)
        )
      }
    },

    markAllRead: () => {
      const ownerId = get().ownerId
      set({
        notifications: get().notifications.map((item) => {
          if (item.read) return item
          const next = { ...item, read: true }
          if (ownerId !== null) {
            saveInBackground(
              putStudioRecord(ownerId, 'notifications', next.id, next)
            )
          }
          return next
        }),
      })
    },

    clear: () => {
      const ownerId = get().ownerId
      const removed = get().notifications
      set({ notifications: [] })
      if (ownerId === null) return
      for (const item of removed) {
        saveInBackground(deleteStudioRecord(ownerId, 'notifications', item.id))
      }
    },
  })
)
