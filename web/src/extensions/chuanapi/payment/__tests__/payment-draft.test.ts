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
import { expect, test } from 'vitest'

import { usePaymentDraft } from '../use-payment-draft'

test('a refresh keeps the local store and product together and undo uses the latest saved pair', () => {
  const base = { storeID: 'store-1', productID: 'one' }
  const incoming = { storeID: 'store-2', productID: 'two' }
  const { result, rerender } = renderHook((value) => usePaymentDraft(value), {
    initialProps: base,
  })
  act(() => result.current.change((prev) => ({ ...prev, productID: 'local' })))
  expect(result.current.changed).toBe(true)
  rerender(incoming)
  expect(result.current.value).toEqual({ ...base, productID: 'local' })
  act(() => result.current.discard())
  expect(result.current.value).toEqual(incoming)
  expect(result.current.changed).toBe(false)
  rerender(base)
  expect(result.current.value).toEqual(base)
})
test('an acknowledgement does not overwrite edits made while saving payment methods', () => {
  const { result, rerender } = renderHook((value) => usePaymentDraft(value), {
    initialProps: ['a'],
  })
  act(() => result.current.change(['b']))
  const submit = result.current
  act(() => result.current.change((prev) => [...prev, 'c']))
  act(() => submit.acknowledge(submit.value))
  rerender(['b'])
  expect(result.current.value).toEqual(['b', 'c'])
  expect(result.current.changed).toBe(true)
  act(() => result.current.discard())
  expect(result.current.value).toEqual(['b'])
})
