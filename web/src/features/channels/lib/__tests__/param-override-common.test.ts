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

import {
  hasOtherOverrides,
  mergePlainOverrides,
  parseOverride,
  plainOverrides,
  withCommonOverride,
} from '../param-override-common'

const rules = { operations: [{ mode: 'delete', path: 'store' }] }

test('a common parameter is saved next to existing rules and removed again', () => {
  const saved = withCommonOverride(JSON.stringify(rules), 'temperature', 0)
  expect(JSON.parse(saved)).toEqual({ ...rules, temperature: 0 })
  expect(
    JSON.parse(withCommonOverride(saved, 'temperature', undefined))
  ).toEqual(rules)
})

test('removing the last parameter leaves the override empty', () => {
  expect(withCommonOverride('{"top_p":0.5}', 'top_p', undefined)).toBe('')
})

test('invalid JSON is never overwritten by the simple fields', () => {
  expect(parseOverride('{"a":')).toBeNull()
  expect(parseOverride('[1]')).toBeNull()
  expect(withCommonOverride('{"a":', 'top_p', 1)).toBe('{"a":')
})

test('saving rules keeps the plain parameters beside them', () => {
  const plain = plainOverrides({ temperature: 0.2, ...rules })
  expect(JSON.parse(mergePlainOverrides(plain, JSON.stringify(rules)))).toEqual(
    { temperature: 0.2, ...rules }
  )
  expect(mergePlainOverrides({}, '')).toBe('')
})

test('the JSON editor opens only when the simple fields cannot show everything', () => {
  expect(hasOtherOverrides({ temperature: 1, max_tokens: 5 })).toBe(false)
  expect(hasOtherOverrides({ store: false })).toBe(true)
  expect(hasOtherOverrides(null)).toBe(true)
})
