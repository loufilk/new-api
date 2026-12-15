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
const maxRemainingMs = 5 * 60 * 1000

export const SUCCESSFUL_PAGE_READ = 1
export const FAILED_PAGE_READ = 2

type Listener = () => void

export const noReadFreshness = {
  subscribe: (_listener: Listener) => () => {},
  getSnapshot: () => 0,
}

// Installed lazily by the admin status GET. Track continuity even if a GET is
// in flight at a visibility/lifecycle change; a late response cannot revive it.
let generation = 0
let listening = false
const listeners = new Set<Listener>()

function invalidate() {
  generation += 1
  listeners.forEach((listener) => listener())
}

export function beginPageReadFreshness() {
  if (!listening) {
    listening = true
    for (const name of ['visibilitychange', 'freeze', 'resume']) {
      document.addEventListener(name, invalidate)
    }
    window.addEventListener('pagehide', invalidate)
    window.addEventListener('pageshow', (event) => {
      // Normal navigation can dispatch pageshow after the first status GET.
      if (event.persisted) {
        invalidate()
      }
    })
  }
  return {
    at: performance.now(),
    generation,
    hidden: document.visibilityState === 'hidden',
  }
}

export function pageReadResponseFreshness(
  started: ReturnType<typeof beginPageReadFreshness>,
  successMs?: number | null,
  failureMs?: number | null
) {
  function deadline(remainingMs?: number | null) {
    if (
      remainingMs == null ||
      !Number.isInteger(remainingMs) ||
      remainingMs <= 0 ||
      remainingMs > maxRemainingMs
    ) {
      return started.at
    }
    // Subtract the entire request/transport time by using its start as the
    // origin. No difference between server and browser wall clocks is needed.
    return started.at + remainingMs
  }
  const success = deadline(successMs)
  const failure = deadline(failureMs)

  function continuous(now: number) {
    return (
      !started.hidden &&
      started.generation === generation &&
      document.visibilityState !== 'hidden' &&
      now >= started.at
    )
  }

  function getSnapshot() {
    const now = performance.now()
    if (!continuous(now)) {
      return 0
    }
    return (
      (now < success ? SUCCESSFUL_PAGE_READ : 0) |
      (now < failure ? FAILED_PAGE_READ : 0)
    )
  }

  function subscribe(listener: Listener) {
    let timer: number | undefined
    function arm() {
      const now = performance.now()
      if (!continuous(now)) {
        return
      }
      const next = Math.min(
        success > now ? success : Infinity,
        failure > now ? failure : Infinity
      )
      if (Number.isFinite(next)) {
        timer = window.setTimeout(
          () => {
            arm()
            listener()
          },
          Math.ceil(next - now)
        )
      }
    }
    function onInvalidation() {
      window.clearTimeout(timer)
      listener()
    }
    listeners.add(onInvalidation)
    arm()
    return () => {
      window.clearTimeout(timer)
      listeners.delete(onInvalidation)
    }
  }

  return { subscribe, getSnapshot }
}
