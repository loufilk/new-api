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
export function formatJsonForEditor(value: string, fallback = '[]') {
  const target = value && value.trim() ? value : fallback
  try {
    const parsed = JSON.parse(target)
    return JSON.stringify(parsed, null, 2)
  } catch {
    return target
  }
}

export function normalizeJsonString(value: string, fallback = '[]') {
  const target = value && value.trim() ? value : fallback
  try {
    const parsed = JSON.parse(target)
    return JSON.stringify(parsed)
  } catch {
    return target.trim()
  }
}

// IDs are persisted in legacy option JSON and identify rows for edit/delete.
export function parseContentRows<T extends { id: number }>(data: string): T[] {
  try {
    const rows = JSON.parse(data || '[]')
    if (!Array.isArray(rows)) return []

    const reserved = new Set<number>()
    for (const row of rows) {
      if (Number.isSafeInteger(row.id) && row.id > 0) reserved.add(row.id)
    }
    const used = new Set<number>()
    let available = 1
    return rows.map((row, index) => {
      let id = row.id
      if (!reserved.has(id) || used.has(id)) {
        id = index + 1
        if (reserved.has(id) || used.has(id)) {
          while (reserved.has(available) || used.has(available)) available++
          id = available++
        }
      }
      used.add(id)
      return { ...row, id }
    })
  } catch {
    return []
  }
}

export function nextContentRowId(rows: readonly { id: number }[]) {
  let maxId = 0
  for (const row of rows) maxId = Math.max(maxId, row.id)
  if (maxId < Number.MAX_SAFE_INTEGER) return maxId + 1

  const used = new Set(rows.map((row) => row.id))
  let id = 1
  while (used.has(id)) id++
  return id
}
