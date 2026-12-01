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
export type StudioCollection =
  | 'assets'
  | 'canvases'
  | 'tasks'
  | 'notifications'
  | 'preferences'

/** Where studio data is kept: this browser, or the account's cloud storage. */
export type StudioStorageMode = 'local' | 'remote'

export type StudioStorageUsage = { bytes: number; limit: number }

/** One place records and blobs can be kept. Every call is scoped to an account. */
export type StudioStorageBackend = {
  listRecords: <T>(
    ownerId: number,
    collection: StudioCollection
  ) => Promise<T[]>
  putRecord: (
    ownerId: number,
    collection: StudioCollection,
    id: string,
    value: unknown
  ) => Promise<void>
  deleteRecord: (
    ownerId: number,
    collection: StudioCollection,
    id: string
  ) => Promise<void>
  putBlob: (ownerId: number, key: string, blob: Blob) => Promise<void>
  /** Null when the blob is missing or cannot be read. */
  getBlob: (ownerId: number, key: string) => Promise<Blob | null>
  deleteBlob: (ownerId: number, key: string) => Promise<void>
}
