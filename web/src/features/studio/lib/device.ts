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

const STORAGE_KEY = 'studio-device-id'

let memoryId: string | null = null

/**
 * Stable id of this browser profile. A task records the device that runs it,
 * so other devices of the same account show the task without driving it.
 */
export function getStudioDeviceId(): string {
  try {
    const stored = localStorage.getItem(STORAGE_KEY)
    if (stored) return stored
    const created = nanoid()
    localStorage.setItem(STORAGE_KEY, created)
    return created
  } catch {
    // Storage is blocked: the id lasts for this tab.
    memoryId ??= nanoid()
    return memoryId
  }
}
