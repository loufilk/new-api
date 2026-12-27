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
import { act, renderHook } from '@testing-library/react'
import { afterEach, expect, test } from 'vitest'

import { useAuthStore } from '@/stores/auth-store'

import { fillSampleKey, useSampleKey, useSampleKeyStore } from '../sample-key'

const secret = 'sk-abcdef1234567890'

afterEach(() => {
  useSampleKeyStore.getState().setKey(null)
  useAuthStore.getState().auth.reset()
})

test.each([
  [
    'curl -H "Authorization: Bearer $WANCHUAN_API_KEY"',
    `curl -H "Authorization: Bearer ${secret}"`,
  ],
  ['api_key=os.environ["WANCHUAN_API_KEY"],', `api_key="${secret}",`],
  ['apiKey: process.env.WANCHUAN_API_KEY,', `apiKey: "${secret}",`],
  [
    '$env:WANCHUAN_API_KEY = "替换为控制台创建的密钥"',
    `$env:WANCHUAN_API_KEY = "${secret}"`,
  ],
  [
    '$env:ANTHROPIC_AUTH_TOKEN = "$env:WANCHUAN_API_KEY"',
    `$env:ANTHROPIC_AUTH_TOKEN = "${secret}"`,
  ],
  ['env_key = "WANCHUAN_API_KEY"', 'env_key = "WANCHUAN_API_KEY"'],
])('fills %s without breaking the sample', (code, expected) => {
  expect(fillSampleKey(code, secret)).toBe(expected)
})

test('the page shows a masked key and only the copied text has the full one', () => {
  useAuthStore.getState().auth.setUser({ id: 7, username: 'user', role: 1 })
  const { result } = renderHook(() => useSampleKey())
  const code = 'Bearer $WANCHUAN_API_KEY'
  expect(result.current.show(code)).toBe(code)

  act(() => useSampleKeyStore.getState().setKey({ id: 1, owner: 7, secret }))
  const shown = result.current.show(code)
  expect(shown).not.toContain(secret)
  expect(result.current.reveal(shown)).toBe(`Bearer ${secret}`)

  act(() =>
    useAuthStore.getState().auth.setUser({ id: 8, username: 'other', role: 1 })
  )
  expect(result.current.show(code)).toBe(code)
})
