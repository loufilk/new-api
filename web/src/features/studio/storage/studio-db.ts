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
import { t } from 'i18next'
import { toast } from 'sonner'
import { create } from 'zustand'

import {
  STUDIO_STORAGE_LOAD_FAILED,
  STUDIO_STORAGE_SAVE_FAILED,
  StudioStorageError,
} from './errors'
import { localStudioStorage } from './local-backend'
import {
  fetchStudioStorageEnabled,
  fetchStudioStorageUsage,
  remoteStudioStorage,
} from './remote-backend'
import type {
  StudioCollection,
  StudioStorageBackend,
  StudioStorageMode,
  StudioStorageUsage,
} from './types'

export { resetStudioMemoryStorage } from './local-backend'
export type { StudioCollection, StudioStorageMode } from './types'

/**
 * Persistence for the studio. Stores call the functions below; where the data
 * goes is decided once per page load by `initStudioStorage`: the account's
 * cloud storage when the gateway has it configured, otherwise this browser.
 * Until that decision (and in tests that never ask) the browser is used.
 */
type StorageState = {
  mode: StudioStorageMode
  /** The status request is in flight; nothing may hydrate yet. */
  deciding: boolean
  /** Cloud usage of the account. Null with local storage or before it loads. */
  usage: StudioStorageUsage | null
}

const INITIAL_STATE: StorageState = {
  mode: 'local',
  deciding: false,
  usage: null,
}

/** A failure toast is not repeated while the previous one is still fresh. */
const FAILURE_TOAST_INTERVAL_MS = 10_000

export const useStudioStorageStore = create<StorageState>(() => INITIAL_STATE)

let decision: Promise<StudioStorageMode> | null = null
const lastFailureToast = new Map<string, number>()

function backend(): StudioStorageBackend {
  return useStudioStorageStore.getState().mode === 'remote'
    ? remoteStudioStorage
    : localStudioStorage
}

/** Ask the gateway once per page load where studio data lives. */
export function initStudioStorage(): Promise<StudioStorageMode> {
  if (decision) return decision
  useStudioStorageStore.setState({ deciding: true })
  decision = fetchStudioStorageEnabled()
    .catch(() => false)
    .then((enabled) => {
      const mode: StudioStorageMode = enabled ? 'remote' : 'local'
      useStudioStorageStore.setState({ mode, deciding: false })
      return mode
    })
  return decision
}

export function getStudioStorageMode(): StudioStorageMode {
  return useStudioStorageStore.getState().mode
}

/** Test hook: forget the storage decision and go back to the browser. */
export function resetStudioStorage(): void {
  decision = null
  lastFailureToast.clear()
  useStudioStorageStore.setState(INITIAL_STATE)
}

export function listStudioRecords<T>(
  ownerId: number,
  collection: StudioCollection
): Promise<T[]> {
  return backend().listRecords<T>(ownerId, collection)
}

export function putStudioRecord(
  ownerId: number,
  collection: StudioCollection,
  id: string,
  value: unknown
): Promise<void> {
  return backend().putRecord(ownerId, collection, id, value)
}

export function deleteStudioRecord(
  ownerId: number,
  collection: StudioCollection,
  id: string
): Promise<void> {
  return backend().deleteRecord(ownerId, collection, id)
}

export function putStudioBlob(
  ownerId: number,
  key: string,
  blob: Blob
): Promise<void> {
  return backend().putBlob(ownerId, key, blob)
}

export function getStudioBlob(
  ownerId: number,
  key: string
): Promise<Blob | null> {
  return backend().getBlob(ownerId, key)
}

export function deleteStudioBlob(ownerId: number, key: string): Promise<void> {
  return backend().deleteBlob(ownerId, key)
}

function toastStorageFailure(message: string): void {
  const now = Date.now()
  const last = lastFailureToast.get(message)
  if (last !== undefined && now - last < FAILURE_TOAST_INTERVAL_MS) return
  lastFailureToast.set(message, now)
  toast.error(t(message))
}

/**
 * Tell the user that a cloud write did not go through; the in-memory state is
 * kept. A burst of failures shows one toast. Browser-local writes stay quiet,
 * as before.
 */
export function reportStudioSaveFailure(error: unknown): void {
  if (getStudioStorageMode() !== 'remote') return
  toastStorageFailure(
    error instanceof StudioStorageError
      ? error.message
      : STUDIO_STORAGE_SAVE_FAILED
  )
}

/** Tell the user that their cloud data could not be read. */
export function reportStudioLoadFailure(): void {
  if (getStudioStorageMode() !== 'remote') return
  toastStorageFailure(STUDIO_STORAGE_LOAD_FAILED)
}

/** Fire-and-forget write whose failure is reported instead of lost. */
export function saveInBackground(write: Promise<unknown>): void {
  write.catch(reportStudioSaveFailure)
}

/** Reload the account's cloud usage. Does nothing with local storage. */
export async function refreshStudioStorageUsage(): Promise<void> {
  if (getStudioStorageMode() !== 'remote') return
  try {
    const usage = await fetchStudioStorageUsage()
    if (usage) useStudioStorageStore.setState({ usage })
  } catch {
    // The meter keeps its last value; nothing depends on it.
  }
}

/**
 * Two readings of one collection as a single newest-first list. A record
 * present in both is taken from `preferred`.
 */
export function mergeStudioRecords<T extends { id: string }>(
  preferred: T[],
  others: T[],
  time: (record: T) => number
): T[] {
  const taken = new Set(preferred.map((record) => record.id))
  return [
    ...preferred,
    ...others.filter((record) => !taken.has(record.id)),
  ].sort((a, b) => time(b) - time(a))
}

/**
 * `next` with every record that did not change replaced by its object in
 * `previous`, so subscribers of an unchanged record do not render again.
 * Returns `previous` itself when the whole list is unchanged.
 */
export function keepUnchangedStudioRecords<T extends { id: string }>(
  previous: T[],
  next: T[]
): T[] {
  const known = new Map(previous.map((record) => [record.id, record]))
  const kept = next.map((record) => {
    const before = known.get(record.id)
    if (!before || before === record) return record
    return JSON.stringify(before) === JSON.stringify(record) ? before : record
  })
  const unchanged =
    kept.length === previous.length &&
    kept.every((record, index) => record === previous[index])
  return unchanged ? previous : kept
}
