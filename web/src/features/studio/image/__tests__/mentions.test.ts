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

import { findMentionStart, insertMention } from '../lib/mentions'

describe('findMentionStart', () => {
  it('finds the @ being typed at the caret', () => {
    expect(findMentionStart('a cat like @', 12)).toBe(11)
  })

  it('keeps matching while the user types after the @', () => {
    expect(findMentionStart('use @Im', 7)).toBe(4)
  })

  it('returns null once a space ends the mention', () => {
    expect(findMentionStart('use @Image 1 as', 15)).toBeNull()
  })

  it('returns null when there is no @ before the caret', () => {
    expect(findMentionStart('plain @later', 5)).toBeNull()
  })
})

describe('insertMention', () => {
  it('replaces the typed @ with the reference token and keeps the rest', () => {
    const result = insertMention('style of @ please', 9, 10, 2)

    expect(result.text).toBe('style of @Image 2  please')
    expect(result.caret).toBe(18)
  })
})
