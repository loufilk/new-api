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
import {
  defaultParseSearch,
  defaultStringifySearch,
} from '@tanstack/react-router'
import { expect, test } from 'vitest'

import { parseCanvasLinkSearch, stringifyCanvasLinkSearch } from '../search'

const callback = 'https://canvas.example.com/api/auth/callback'

test.each([
  '123456789012345678901234567890',
  'true',
  'null',
  '{"requested":"canvas"}',
  'opaque+state/with="symbols"',
])(
  'keeps opaque state %s intact through route parsing and sign-in return URLs',
  (state) => {
    const params = new URLSearchParams({ redirect_uri: callback, state })
    const parsed = parseCanvasLinkSearch(`?${params}`)
    expect(parsed).toMatchObject({ redirect_uri: callback, state })
    const serialized = stringifyCanvasLinkSearch(parsed)
    expect(new URLSearchParams(serialized).get('state')).toBe(state)
    const signIn = stringifyCanvasLinkSearch({
      redirect: `/canvas-link${serialized}`,
    })
    const returnUrl = parseCanvasLinkSearch(signIn).redirect as string
    expect(
      parseCanvasLinkSearch(
        new URL(returnUrl, 'https://main.example.com').search
      )
    ).toMatchObject({ redirect_uri: callback, state })
  }
)

test('preserves duplicate authorization parameters so consent can reject them', () => {
  const params = new URLSearchParams([
    ['redirect_uri', callback],
    ['state', '123'],
    ['state', '456'],
  ])
  const roundTrip = stringifyCanvasLinkSearch(
    parseCanvasLinkSearch(`?${params}`)
  )
  expect(new URLSearchParams(roundTrip).getAll('state')).toEqual(['123', '456'])
})

test('keeps the router serialization contract for ordinary filters', () => {
  const search = '?page=2&enabled=true&filters=%7B%22model%22%3A%22sample%22%7D'
  expect(parseCanvasLinkSearch(search)).toEqual(defaultParseSearch(search))
  const values = {
    page: 2,
    enabled: true,
    filters: { model: 'sample' },
    groups: ['default', 'canvas'],
  }
  expect(stringifyCanvasLinkSearch(values)).toBe(defaultStringifySearch(values))
  expect(parseCanvasLinkSearch(stringifyCanvasLinkSearch(values))).toEqual(
    values
  )
})
