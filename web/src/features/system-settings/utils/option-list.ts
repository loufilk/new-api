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
function isRow(item: unknown): item is Record<string, unknown> {
  return typeof item === 'object' && item !== null && !Array.isArray(item)
}
function validId(id: unknown): id is number {
  return typeof id === 'number' && Number.isSafeInteger(id) && id > 0
}

/** Reserve existing IDs first: a legacy row without an ID must never end up
 * sharing an edit or delete action with a different row. A corrupt list is
 * distinct from an empty one so the caller cannot overwrite it accidentally. */
export function parseOptionList<T extends { id: number }>(
  data: string | undefined
): T[] | null {
  try {
    const parsed: unknown = JSON.parse(data || '[]')
    if (!Array.isArray(parsed) || !parsed.every(isRow)) return null
    const reserved = new Set(parsed.map((item) => item.id).filter(validId))
    const used = new Set<number>()
    let free = 1
    return parsed.map((item) => {
      let id: number
      if (validId(item.id) && !used.has(item.id)) {
        id = item.id
      } else {
        while (reserved.has(free) || used.has(free)) free++
        id = free++
      }
      used.add(id)
      return { ...item, id } as T
    })
  } catch {
    return null
  }
}

/** Adds a row, or replaces the row with the given id. */
export function putOptionListItem<T extends { id: number }>(
  items: T[],
  values: Omit<T, 'id'>,
  id?: number
): T[] {
  if (id !== undefined) {
    return items.map((item) => (item.id === id ? { ...item, ...values } : item))
  }
  const ids = new Set(items.map((item) => item.id))
  let nextId = items.reduce((next, item) => Math.max(next, item.id + 1), 1)
  if (!Number.isSafeInteger(nextId)) {
    nextId = 1
    while (ids.has(nextId)) nextId++
  }
  return [...items, { ...values, id: nextId } as T]
}
