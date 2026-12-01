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

import type { StudioAssetSource } from '../types'
import { StudioStorageError } from './errors'
import { localStudioStorage } from './local-backend'
import { remoteStudioStorage } from './remote-backend'
import type { StudioCollection } from './types'

/**
 * One-time copy of the data an account created in this browser to its cloud
 * storage, per collection:
 *
 * - it starts only when the server collection is empty and the browser has
 *   records, so a non-empty server collection is never overwritten;
 * - a marker in localStorage remembers a copy that was started, so an
 *   interrupted copy continues with the records the server does not have yet;
 * - the browser copy is never deleted.
 */
type UploadState = 'started' | 'done'
type UploadProgress = Partial<Record<StudioCollection, UploadState>>
type StoredRecord = { id: string; source?: StudioAssetSource }

let announced = false

function progressKey(ownerId: number): string {
  return `studio-storage-upload:v1:user:${ownerId}`
}

function readProgress(ownerId: number): UploadProgress {
  try {
    const parsed: unknown = JSON.parse(
      localStorage.getItem(progressKey(ownerId)) ?? '{}'
    )
    return parsed && typeof parsed === 'object'
      ? (parsed as UploadProgress)
      : {}
  } catch {
    return {}
  }
}

function writeProgress(
  ownerId: number,
  collection: StudioCollection,
  state: UploadState
): void {
  try {
    localStorage.setItem(
      progressKey(ownerId),
      JSON.stringify({ ...readProgress(ownerId), [collection]: state })
    )
  } catch {
    // Without the marker an interrupted copy is not resumed; nothing is lost.
  }
}

/**
 * Copy one collection up when the rules above allow it. Returns how many
 * records were uploaded. Rejects when the server cannot be reached or is
 * full; the next page load continues where this one stopped.
 */
export async function uploadLocalStudioData(
  ownerId: number,
  collection: StudioCollection
): Promise<number> {
  const state = readProgress(ownerId)[collection]
  if (state === 'done') return 0
  const local = await localStudioStorage.listRecords<StoredRecord>(
    ownerId,
    collection
  )
  if (local.length === 0) return 0
  const remote = await remoteStudioStorage.listRecords<StoredRecord>(
    ownerId,
    collection
  )
  if (remote.length > 0 && state !== 'started') {
    writeProgress(ownerId, collection, 'done')
    return 0
  }
  writeProgress(ownerId, collection, 'started')
  const present = new Set(remote.map((record) => record.id))
  const missing = local.filter((record) => !present.has(record.id))
  if (missing.length > 0 && !announced) {
    announced = true
    toast.info(
      t('Copying the studio data saved in this browser to your cloud storage.')
    )
  }
  let uploaded = 0
  for (const record of missing) {
    try {
      // Bytes first: a record on the server always has its blob.
      if (record.source?.type === 'blob') {
        const key = record.source.blobKey
        const blob = await localStudioStorage.getBlob(ownerId, key)
        if (blob) await remoteStudioStorage.putBlob(ownerId, key, blob)
      }
      await remoteStudioStorage.putRecord(
        ownerId,
        collection,
        record.id,
        record
      )
      uploaded += 1
    } catch (error) {
      // An item the server will never take must not block the others.
      if (error instanceof StudioStorageError && error.code === 'rejected') {
        continue
      }
      throw error
    }
  }
  writeProgress(ownerId, collection, 'done')
  return uploaded
}

/** Test hook: show the "copying" notice again. */
export function resetStudioUploadNotice(): void {
  announced = false
}
