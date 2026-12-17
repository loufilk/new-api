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
  useQuery,
  useQueryClient,
  type QueryKey,
} from '@tanstack/react-query'

import type { ApiRequestConfig } from '@/lib/api'
import { getAuthSessionEpoch } from '@/lib/auth-session'
import { ROLE } from '@/lib/roles'
import { createServerError } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { deploymentsQueryKeys } from './query-keys'

// Keep a short-lived in-memory key. Never include a user ID, SID, credential
// or service response. The auth epoch already changes across session owners.
let roleEpoch = 0
useAuthStore.subscribe((next, previous) => {
  if (next.auth.user?.role !== previous.auth.user?.role) roleEpoch++
})

function ownerFor(role: number | undefined) {
  if (role !== ROLE.ADMIN && role !== ROLE.SUPER_ADMIN) return null
  return `${getAuthSessionEpoch()}:${roleEpoch}:${role}`
}
export function useDeploymentOwner() {
  return useAuthStore((state) => ownerFor(state.auth.user?.role))
}
export function deploymentOwnerIsCurrent(owner: string | null) {
  return (
    owner !== null &&
    owner === ownerFor(useAuthStore.getState().auth.user?.role)
  )
}
export function deploymentListPrefix(owner: string | null) {
  return [...deploymentsQueryKeys.lists(), owner] as const
}
export function deploymentListKey(
  owner: string | null,
  filters: Parameters<typeof deploymentsQueryKeys.list>[0]
) {
  return [...deploymentListPrefix(owner), filters] as const
}

export type DeploymentReadScope = { owner: string; generation: number }
let dialogSequence = 0
export function newDeploymentReadScope(owner: string): DeploymentReadScope {
  return { owner, generation: ++dialogSequence }
}
export function deploymentLookupKey(
  scope: DeploymentReadScope,
  ...key: unknown[]
) {
  return [
    'deployment-owned-lookup',
    scope.owner,
    scope.generation,
    ...key,
  ] as const
}

export async function readOwnedDeployment<T>(
  owner: string | null,
  read: (signal: AbortSignal) => Promise<T>,
  signal?: AbortSignal,
  preserveTerminalReadSignOut = true
) {
  if (!deploymentOwnerIsCurrent(owner) || signal?.aborted)
    throw new CancelledError()
  // Caller-owned signal prevents Axios from sharing a GET with an earlier
  // owner whose role changed without changing the sign-in session ID.
  const controller = new AbortController()
  const startedEpoch = getAuthSessionEpoch()
  const abort = () => {
    const auth = useAuthStore.getState().auth
    // The existing 401 interceptor may have just reset this exact session.
    // Let that read finish its terminal-logout handling. Its data is still
    // discarded below; a replacement identity or any write always aborts.
    if (
      preserveTerminalReadSignOut &&
      getAuthSessionEpoch() === startedEpoch + 1 &&
      !auth.user &&
      !auth.session
    ) return
    controller.abort()
  }
  signal?.addEventListener('abort', abort, { once: true })
  const unsubscribe = useAuthStore.subscribe(() => {
    if (!deploymentOwnerIsCurrent(owner)) abort()
  })
  try {
    const data = await read(controller.signal)
    if (controller.signal.aborted || !deploymentOwnerIsCurrent(owner))
      throw new CancelledError()
    return data
  } catch (error) {
    if (controller.signal.aborted || !deploymentOwnerIsCurrent(owner))
      throw new CancelledError()
    throw error
  } finally {
    signal?.removeEventListener('abort', abort)
    unsubscribe()
  }
}
export function writeOwnedDeployment<T>(
  scope: DeploymentReadScope,
  canDispatch: () => boolean,
  write: (config: ApiRequestConfig) => Promise<T>
) {
  return readOwnedDeployment(
    scope.owner,
    (signal) => {
      if (!canDispatch()) throw new CancelledError()
      return write({ signal, skipAuthRefresh: true, skipErrorHandler: true })
    },
    undefined,
    false
  )
}

type Reply<T> = { success: boolean; data?: T }
export async function requireDeploymentData<T extends object>(
  load: () => Promise<Reply<T>>
) {
  const reply = await load()
  if (
    reply?.success !== true ||
    !reply.data ||
    typeof reply.data !== 'object' ||
    Array.isArray(reply.data)
  )
    throw createServerError(reply, 'Failed to load')
  return reply.data
}

export async function requireDeploymentDetails(
  deploymentId: string | number,
  load: () => Promise<Reply<Record<string, unknown>>>
) {
  const details = await requireDeploymentData(load)
  if (
    typeof details.id !== 'string' ||
    !details.id ||
    details.id !== String(deploymentId)
  )
    throw new Error('Deployment details unavailable')
  return details
}

// A visible successful check is usable only while its exact key resolution
// is still fresh. React rendering can lag a pending invalidation.
export function useDeploymentCheck<T>(
  scope: DeploymentReadScope,
  key: QueryKey,
  enabled: boolean,
  load: (signal: AbortSignal) => Promise<T>,
  freshMs = 30_000
) {
  const client = useQueryClient()
  const active = enabled && deploymentOwnerIsCurrent(scope.owner)
  const query = useQuery({
    queryKey: key,
    queryFn: ({ signal }) => readOwnedDeployment(scope.owner, load, signal),
    enabled: active,
    retry: false,
    gcTime: 0,
    staleTime: freshMs,
    meta: { errorToast: false, redirectOnInternalServerError: false },
  })
  const snapshot = client.getQueryState(key)
  const ready =
    active &&
    query.isSuccess &&
    !query.isStale &&
    !query.isFetching &&
    !query.isPaused
  return {
    ready,
    pending: active && !query.isPaused && (query.isPending || query.isFetching),
    data: ready ? query.data : undefined,
    retry: () => {
      if (active && deploymentOwnerIsCurrent(scope.owner))
        void query.refetch({ cancelRefetch: false })
    },
    current: () => {
      const live = client.getQueryState(key)
      return (
        ready &&
        deploymentOwnerIsCurrent(scope.owner) &&
        live === snapshot &&
        live?.status === 'success' &&
        live.fetchStatus === 'idle' &&
        !live.isInvalidated &&
        live.data === query.data &&
        Date.now() - live.dataUpdatedAt < freshMs
      )
    },
  }
}
