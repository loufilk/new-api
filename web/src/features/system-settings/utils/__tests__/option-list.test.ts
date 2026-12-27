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
import { expect, it } from 'vitest'

import { parseOptionList, putOptionListItem } from '../option-list'

it('repairs missing and duplicate legacy IDs without changing the selected neighbour', () => {
  const rows = parseOptionList<{ id: number; content: string }>(
    JSON.stringify([
      { content: 'Old' },
      { id: 1, content: 'Keep' },
      { id: 1, content: 'Duplicate' },
      { id: 8, content: 'Last' },
    ])
  )
  expect(rows).not.toBeNull()
  if (!rows) throw new Error('valid list')
  expect(new Set(rows.map((row) => row.id)).size).toBe(4)
  expect(rows[1].id).toBe(1)
  expect(
    putOptionListItem(rows, { content: 'Edited' }, rows[0].id).map(
      (row) => row.content
    )
  ).toEqual(['Edited', 'Keep', 'Duplicate', 'Last'])
})
