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

import { getStudioDeviceId } from '../lib/device'
import {
  deleteStudioRecord,
  keepUnchangedStudioRecords,
  listStudioRecords,
  mergeStudioRecords,
  putStudioRecord,
  saveInBackground,
} from '../storage/studio-db'
import type { StudioTask } from '../types'

const MAX_TASKS = 200

type TaskState = {
  ownerId: number | null
  hydrated: boolean
  tasks: StudioTask[]
  hydrate: (ownerId: number) => Promise<void>
  addTask: (task: StudioTask) => void
  updateTask: (id: string, change: Partial<StudioTask>) => void
  /** The same change to several tasks in one state update. */
  updateTasks: (ids: string[], change: Partial<StudioTask>) => void
  removeTasks: (ids: string[]) => void
  /**
   * Re-read tasks to pick up other devices' progress. Resolves true when a
   * task of another device has finished since the last look.
   */
  refresh: () => Promise<boolean>
}

export const useStudioTaskStore = create<TaskState>((set, get) => ({
  ownerId: null,
  hydrated: false,
  tasks: [],

  hydrate: async (ownerId) => {
    if (get().ownerId === ownerId && get().hydrated) return
    set({ ownerId, hydrated: false, tasks: [] })
    const stored = await listStudioRecords<StudioTask>(ownerId, 'tasks')
    if (get().ownerId !== ownerId) return
    set({
      tasks: mergeStudioRecords(get().tasks, stored, (task) => task.createdAt),
      hydrated: true,
    })
  },

  addTask: (task) => {
    const ownerId = get().ownerId
    const all = [task, ...get().tasks]
    set({ tasks: all.slice(0, MAX_TASKS) })
    if (ownerId === null) return
    saveInBackground(putStudioRecord(ownerId, 'tasks', task.id, task))
    for (const dropped of all.slice(MAX_TASKS)) {
      saveInBackground(deleteStudioRecord(ownerId, 'tasks', dropped.id))
    }
  },

  updateTask: (id, change) => get().updateTasks([id], change),

  updateTasks: (ids, change) => {
    const ownerId = get().ownerId
    const targets = new Set(ids)
    set({
      tasks: get().tasks.map((task) => {
        if (!targets.has(task.id)) return task
        const next = { ...task, ...change }
        if (ownerId !== null) {
          saveInBackground(putStudioRecord(ownerId, 'tasks', task.id, next))
        }
        return next
      }),
    })
  },

  refresh: async () => {
    const ownerId = get().ownerId
    if (ownerId === null || !get().hydrated) return false
    const stored = await listStudioRecords<StudioTask>(ownerId, 'tasks')
    if (get().ownerId !== ownerId) return false
    const deviceId = getStudioDeviceId()
    const before = new Map(get().tasks.map((task) => [task.id, task]))
    // This device is the authority on the tasks it is running: their state
    // in memory is newer than any copy read back from storage.
    const mine = get().tasks.filter(
      (task) => task.deviceId === deviceId && isStudioTaskActive(task)
    )
    const kept = new Set(mine.map((task) => task.id))
    const others = stored.filter((task) => !kept.has(task.id))
    const tasks = keepUnchangedStudioRecords(
      get().tasks,
      [...mine, ...others].sort((a, b) => b.createdAt - a.createdAt)
    )
    if (tasks !== get().tasks) set({ tasks })
    return others.some(
      (task) =>
        task.status === 'succeeded' &&
        before.get(task.id)?.status !== 'succeeded'
    )
  },

  removeTasks: (ids) => {
    const ownerId = get().ownerId
    const targets = new Set(ids)
    set({ tasks: get().tasks.filter((task) => !targets.has(task.id)) })
    if (ownerId === null) return
    for (const id of ids) {
      saveInBackground(deleteStudioRecord(ownerId, 'tasks', id))
    }
  },
}))

export function isStudioTaskActive(task: StudioTask): boolean {
  return task.status === 'queued' || task.status === 'running'
}
