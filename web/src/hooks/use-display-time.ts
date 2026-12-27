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
import { useSyncExternalStore } from 'react'

// Relative timestamps and status labels share one timer even in long tables.
// This clock is for display. Check a fresh timestamp when authorizing an action.
const listeners = new Set<() => void>()
let interval: ReturnType<typeof setInterval> | undefined

function subscribe(notify: () => void) {
  listeners.add(notify)
  if (listeners.size === 1) {
    interval = setInterval(() => {
      for (const listener of listeners) listener()
    }, 30_000)
  }
  return () => {
    listeners.delete(notify)
    if (!listeners.size) clearInterval(interval)
  }
}

const readSecond = () => Math.floor(Date.now() / 1000) * 1000
const serverTime = () => 0

export function useDisplayTime() {
  return useSyncExternalStore(subscribe, readSecond, serverTime)
}
