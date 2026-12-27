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
import { expect, test } from 'vitest'

import { groupByMonth } from '../group-by-month'

test('entries are grouped by month, newest first, undated last', () => {
  const months = groupByMonth([
    { id: 1, content: 'old', publishDate: '2026-11-03T12:00:00' },
    { id: 2, content: 'no date' },
    { id: 3, content: 'early', publishDate: '2026-12-02T12:00:00' },
    { id: 4, content: 'late', publishDate: '2026-12-20T12:00:00' },
    { id: 5, content: 'bad date', publishDate: 'soon' },
  ])

  expect(months.map((month) => month.key)).toEqual([
    '2026-12',
    '2026-11',
    'undated',
  ])
  expect(months.map((month) => month.items.map((item) => item.id))).toEqual([
    [4, 3],
    [1],
    [2, 5],
  ])
})

test('no entries give no months', () => {
  expect(groupByMonth([])).toEqual([])
})
