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
import { describe, expect, it } from 'vitest'

import { nextContentRowId, parseContentRows } from '../utils'

describe('content editor row identity', () => {
  it('keeps existing IDs and gives legacy or duplicate rows distinct IDs', () => {
    const input = [
      { name: 'legacy' },
      { id: 1, extra: true },
      { id: 1 },
      { id: 4 },
    ]
    const rows = parseContentRows(JSON.stringify(input))
    expect(rows).toEqual([
      { id: 2, name: 'legacy' },
      { id: 1, extra: true },
      { id: 3 },
      { id: 4 },
    ])
    expect(parseContentRows(JSON.stringify(rows))).toEqual(rows)
    expect(nextContentRowId(rows)).toBe(5)
  })

  it('allocates a safe unused ID at the numeric limit', () => {
    expect(nextContentRowId([{ id: 1 }, { id: Number.MAX_SAFE_INTEGER }])).toBe(
      2
    )
  })

  it('handles empty, malformed and non-list option data', () => {
    for (const input of ['', '{', 'null', '{}'])
      expect(parseContentRows(input)).toEqual([])
  })
})
