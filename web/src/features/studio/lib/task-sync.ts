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
import { useStudioAssetStore } from '../stores/asset-store'
import { useStudioNotificationStore } from '../stores/notification-store'
import { useStudioTaskStore } from '../stores/task-store'
import { resumeStudioTasks } from './task-runner'

/** How often a visible studio page looks for other devices' changes. */
export const TASK_SYNC_INTERVAL_MS = 15_000

let inFlight: Promise<void> | null = null

/**
 * Pull what other devices of the account did since the last look: task
 * progress, finished results and notifications. Tasks this device is running
 * stay as they are in memory; a task whose device went silent is taken over
 * or closed by `resumeStudioTasks`.
 */
export function syncStudioTasks(): Promise<void> {
  if (inFlight) return inFlight
  inFlight = (async () => {
    try {
      const [finished] = await Promise.all([
        useStudioTaskStore.getState().refresh(),
        useStudioNotificationStore.getState().refresh(),
      ])
      if (finished) await useStudioAssetStore.getState().refresh()
      resumeStudioTasks()
    } catch {
      // Storage is unreachable right now; the next round tries again.
    } finally {
      inFlight = null
    }
  })()
  return inFlight
}
