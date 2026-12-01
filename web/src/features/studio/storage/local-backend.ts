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
import type { StudioCollection, StudioStorageBackend } from './types'

/**
 * Browser-side persistence for the studio.
 *
 * Records and blobs live in IndexedDB and are scoped by account id, so two
 * accounts sharing a browser never see each other's assets. When IndexedDB is
 * unavailable (private mode, tests) the same API works on memory and the data
 * lasts until the tab closes.
 */
const DB_NAME = 'wanchuan-studio'
const DB_VERSION = 1
const RECORD_STORE = 'records'
const BLOB_STORE = 'blobs'

const memoryRecords = new Map<string, unknown>()
const memoryBlobs = new Map<string, Blob>()

let databasePromise: Promise<IDBDatabase | null> | null = null

function openDatabase(): Promise<IDBDatabase | null> {
  if (databasePromise) return databasePromise
  databasePromise = new Promise((resolve) => {
    if (typeof indexedDB === 'undefined') {
      resolve(null)
      return
    }
    let request: IDBOpenDBRequest
    try {
      request = indexedDB.open(DB_NAME, DB_VERSION)
    } catch {
      resolve(null)
      return
    }
    request.addEventListener('upgradeneeded', () => {
      const db = request.result
      if (!db.objectStoreNames.contains(RECORD_STORE)) {
        db.createObjectStore(RECORD_STORE)
      }
      if (!db.objectStoreNames.contains(BLOB_STORE)) {
        db.createObjectStore(BLOB_STORE)
      }
    })
    request.addEventListener('success', () => resolve(request.result))
    request.addEventListener('error', () => resolve(null))
    request.addEventListener('blocked', () => resolve(null))
  })
  return databasePromise
}

function settle<T>(request: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    request.addEventListener('success', () => resolve(request.result))
    request.addEventListener('error', () =>
      reject(request.error ?? new Error('IndexedDB request failed'))
    )
  })
}

function recordPrefix(ownerId: number, collection: StudioCollection): string {
  return `${ownerId}:${collection}:`
}

function blobKeyFor(ownerId: number, key: string): string {
  return `${ownerId}:${key}`
}

async function listRecords<T>(
  ownerId: number,
  collection: StudioCollection
): Promise<T[]> {
  const prefix = recordPrefix(ownerId, collection)
  const db = await openDatabase()
  if (!db) {
    return [...memoryRecords.entries()]
      .filter(([key]) => key.startsWith(prefix))
      .map(([, value]) => value as T)
  }
  const store = db
    .transaction(RECORD_STORE, 'readonly')
    .objectStore(RECORD_STORE)
  const range = IDBKeyRange.bound(prefix, `${prefix}￿`)
  return (await settle(store.getAll(range))) as T[]
}

async function putRecord(
  ownerId: number,
  collection: StudioCollection,
  id: string,
  value: unknown
): Promise<void> {
  const key = `${recordPrefix(ownerId, collection)}${id}`
  const db = await openDatabase()
  if (!db) {
    memoryRecords.set(key, value)
    return
  }
  await settle(
    db
      .transaction(RECORD_STORE, 'readwrite')
      .objectStore(RECORD_STORE)
      .put(value, key)
  )
}

async function deleteRecord(
  ownerId: number,
  collection: StudioCollection,
  id: string
): Promise<void> {
  const key = `${recordPrefix(ownerId, collection)}${id}`
  const db = await openDatabase()
  if (!db) {
    memoryRecords.delete(key)
    return
  }
  await settle(
    db
      .transaction(RECORD_STORE, 'readwrite')
      .objectStore(RECORD_STORE)
      .delete(key)
  )
}

async function putBlob(
  ownerId: number,
  key: string,
  blob: Blob
): Promise<void> {
  const scoped = blobKeyFor(ownerId, key)
  const db = await openDatabase()
  if (!db) {
    memoryBlobs.set(scoped, blob)
    return
  }
  await settle(
    db
      .transaction(BLOB_STORE, 'readwrite')
      .objectStore(BLOB_STORE)
      .put(blob, scoped)
  )
}

async function getBlob(ownerId: number, key: string): Promise<Blob | null> {
  const scoped = blobKeyFor(ownerId, key)
  const db = await openDatabase()
  if (!db) return memoryBlobs.get(scoped) ?? null
  const value = await settle(
    db.transaction(BLOB_STORE, 'readonly').objectStore(BLOB_STORE).get(scoped)
  )
  return (value as Blob | undefined) ?? null
}

async function deleteBlob(ownerId: number, key: string): Promise<void> {
  const scoped = blobKeyFor(ownerId, key)
  const db = await openDatabase()
  if (!db) {
    memoryBlobs.delete(scoped)
    return
  }
  await settle(
    db
      .transaction(BLOB_STORE, 'readwrite')
      .objectStore(BLOB_STORE)
      .delete(scoped)
  )
}

export const localStudioStorage: StudioStorageBackend = {
  listRecords,
  putRecord,
  deleteRecord,
  putBlob,
  getBlob,
  deleteBlob,
}

/** Test hook: forget the memory fallback between cases. */
export function resetStudioMemoryStorage(): void {
  memoryRecords.clear()
  memoryBlobs.clear()
}
