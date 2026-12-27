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
/** Reads a list stored as JSON in a system option, giving old rows an id. */
export function parseOptionList<T extends { id: number }>(
  data: string | undefined
): T[] {
  try {
    const parsed: unknown = JSON.parse(data || '[]')
    if (!Array.isArray(parsed)) return []
    return parsed.map((item, index) => ({ ...item, id: item.id || index + 1 }))
  } catch {
    return []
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
  const nextId = Math.max(0, ...items.map((item) => item.id)) + 1
  return [...items, { ...values, id: nextId } as T]
}
