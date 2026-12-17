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
import {
  CancelledError,
  hashKey,
  useQueryClient,
  type QueryKey,
} from '@tanstack/react-query'
import { useLocation, useRouter } from '@tanstack/react-router'
import { useCallback, useLayoutEffect, useRef, useState } from 'react'

import type { ApiRequestConfig } from '@/lib/api'
import { getAuthSessionEpoch } from '@/lib/auth-session'
import type { OnChangeFn, RowSelectionState } from '@/lib/console-table'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

let roleRevision = 0
useAuthStore.subscribe((next, previous) => {
  const current = next.auth.user
  const prior = previous.auth.user
  const grants = current?.permissions?.admin_permissions
  const previousGrants = prior?.permissions?.admin_permissions
  if (
    current?.role !== prior?.role ||
    current?.status !== prior?.status ||
    (grants !== previousGrants &&
      hashKey([grants ?? {}]) !== hashKey([previousGrants ?? {}]))
  )
    roleRevision++
})

function ownerKey(role?: number) {
  return typeof role === 'number' && role >= ROLE.ADMIN
    ? `${getAuthSessionEpoch()}:${roleRevision}:${role}`
    : null
}
function ownerMatches(owner: string | null) {
  return (
    owner !== null &&
    owner === ownerKey(useAuthStore.getState().auth.user?.role)
  )
}

export function useAdminTableOwner() {
  return useAuthStore((state) => ownerKey(state.auth.user?.role))
}

export async function readAdminTable<T>(
  owner: string | null,
  parent: AbortSignal | undefined,
  read: (signal: AbortSignal) => Promise<T>,
  preserveTerminalReadSignOut = true
) {
  if (parent?.aborted || !ownerMatches(owner)) throw new CancelledError()
  const controller = new AbortController()
  const startedEpoch = getAuthSessionEpoch()
  const abort = () => {
    const auth = useAuthStore.getState().auth
    // Let an already-running GET's existing interceptor handle terminal
    // logout. Its result is still rejected when the owner is gone.
    if (
      preserveTerminalReadSignOut &&
      getAuthSessionEpoch() === startedEpoch + 1 &&
      !auth.user &&
      !auth.session
    )
      return
    controller.abort()
  }
  parent?.addEventListener('abort', abort, { once: true })
  const unsubscribe = useAuthStore.subscribe(() => {
    if (!ownerMatches(owner)) abort()
  })
  try {
    const result = await read(controller.signal)
    if (controller.signal.aborted || !ownerMatches(owner))
      throw new CancelledError()
    return result
  } catch (err) {
    if (controller.signal.aborted || !ownerMatches(owner))
      throw new CancelledError()
    throw err
  } finally {
    unsubscribe()
    parent?.removeEventListener('abort', abort)
  }
}

type Scope = {
  owner: string | null
  keyHash: string
  href: string
  snapshot: object
}

export type AdminTableSelection = {
  generation: number
  rows: RowSelectionState
  isCurrent: () => boolean
  invalidateOwnedLists: (prefix: QueryKey, ownerIndex: number) => void
  run: <T>(write: (config: ApiRequestConfig) => Promise<T>) => Promise<T>
}

type Intent = AdminTableSelection & { scope: Scope }
let sequence = 0
const empty: RowSelectionState = {}

function sameScope(a: Scope | null, b: Scope | null) {
  return (
    !!a &&
    !!b &&
    a.owner === b.owner &&
    a.keyHash === b.keyHash &&
    a.href === b.href &&
    a.snapshot === b.snapshot
  )
}

export function useAdminTableSelection(
  owner: string | null,
  key: QueryKey,
  queryCurrent: boolean
) {
  const client = useQueryClient()
  const router = useRouter()
  const href = useLocation({ select: (location) => location.href })
  const snapshot = client.getQueryState(key)
  const keyHash = hashKey(key)
  const ready =
    owner !== null &&
    queryCurrent &&
    snapshot?.status === 'success' &&
    snapshot.fetchStatus === 'idle' &&
    !snapshot.isInvalidated
  const scope: Scope | null =
    ready && snapshot ? { owner, keyHash, href, snapshot } : null
  const scopeRef = useRef<Scope | null>(null)
  const previous = useRef<Intent | null>(null)
  const [selection, setSelection] = useState<Intent | null>(null)
  const reset = useCallback(() => {
    if (!previous.current) return
    previous.current = null
    setSelection(null)
  }, [])

  useLayoutEffect(() => {
    scopeRef.current = scope
    if (previous.current && !sameScope(previous.current.scope, scope)) {
      previous.current = null
    }
  })
  useLayoutEffect(() => {
    const detach = router.subscribe('onBeforeNavigate', reset)
    return () => {
      detach()
      scopeRef.current = null
      previous.current = null
    }
  }, [router, reset])

  function live() {
    return (
      sameScope(scope, scopeRef.current) &&
      ownerMatches(owner) &&
      router.latestLocation.href === href &&
      client.getQueryState(key) === snapshot
    )
  }
  const apply: OnChangeFn<RowSelectionState> = (updater) => {
    if (!scope || !live()) return
    const last = previous.current
    const base = last && sameScope(last.scope, scope) ? last.rows : empty
    const rows = typeof updater === 'function' ? updater(base) : updater
    if (!Object.values(rows).some(Boolean)) {
      reset()
      return
    }
    const token: Intent = {
      generation: ++sequence,
      scope,
      rows,
      isCurrent: () => previous.current === token && live(),
      invalidateOwnedLists: (prefix, ownerIndex) => {
        // An acknowledged write can outlive this selection. Only refresh read
        // caches for the same present session and role, never the replacement.
        if (!ownerMatches(owner)) return
        void client.invalidateQueries({
          queryKey: prefix,
          predicate: (query) => query.queryKey.at(ownerIndex) === owner,
        })
      },
      run: (write) =>
        readAdminTable(
          owner,
          undefined,
          (signal) => {
            if (!token.isCurrent()) throw new CancelledError()
            return write({
              signal,
              skipAuthRefresh: true,
              skipErrorHandler: true,
            })
          },
          false
        ),
    }
    previous.current = token
    setSelection(token)
  }
  const current =
    selection && sameScope(selection.scope, scope) ? selection : null
  if (selection && !current) setSelection(null)
  return { current, ready, reset, apply, rows: current?.rows ?? empty }
}
