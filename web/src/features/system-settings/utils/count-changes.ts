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
/**
 * Counts changed settings in react-hook-form's `dirtyFields`. A list counts as
 * one setting, however many of its entries changed.
 */
export function countChanges(dirtyFields: unknown): number {
  if (dirtyFields === true) return 1
  if (!dirtyFields || typeof dirtyFields !== 'object') return 0
  if (Array.isArray(dirtyFields)) {
    return dirtyFields.some((item) => countChanges(item) > 0) ? 1 : 0
  }
  return Object.values(dirtyFields).reduce<number>(
    (sum, value) => sum + countChanges(value),
    0
  )
}
