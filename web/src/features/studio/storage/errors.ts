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
/** i18n keys shown when cloud storage refuses or cannot take a write. */
export const STUDIO_STORAGE_FULL =
  'Your cloud storage is full. Delete assets you no longer need.'
export const STUDIO_STORAGE_SAVE_FAILED =
  'Could not save to your cloud storage. Check your connection.'
export const STUDIO_STORAGE_LOAD_FAILED =
  'Could not load your cloud storage. Reload the page to try again.'

export type StudioStorageErrorCode =
  /** The account's quota is used up (HTTP 507). */
  | 'quota_exceeded'
  /** The server will never accept this write (too large, unsupported type). */
  | 'rejected'
  /** Network or server trouble; the same write may work later. */
  | 'unavailable'

/** A failed cloud-storage write. `message` is an i18n key. */
export class StudioStorageError extends Error {
  readonly code: StudioStorageErrorCode

  constructor(code: StudioStorageErrorCode) {
    super(
      code === 'quota_exceeded'
        ? STUDIO_STORAGE_FULL
        : STUDIO_STORAGE_SAVE_FAILED
    )
    this.name = 'StudioStorageError'
    this.code = code
  }
}
