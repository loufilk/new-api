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
import { describe, expect, it, vi } from 'vitest'

import { useContentRowEditor, useContentRows } from '../use-content-draft'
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
    for (const input of ['', '{', 'null', '{}']) {
      expect(parseContentRows(input)).toEqual([])
    }
  })
})

it('retains local row edits until the stored option changes', () => {
  const original = JSON.stringify([{ id: 1, value: 'old' }])
  const view = renderHook(
    ({ data }) => useContentRows<{ id: number; value: string }>(data),
    {
      initialProps: { data: original },
    }
  )
  act(() => view.result.current[1]([{ id: 1, value: 'draft' }]))
  view.rerender({ data: original })
  expect(view.result.current[0][0].value).toBe('draft')
  view.rerender({ data: JSON.stringify([{ id: 1, value: 'updated' }]) })
  expect(view.result.current[0][0].value).toBe('updated')
})

it('ignores late validation for a closed dialog and retains new rows added during validation', () => {
  const row = { id: 2, value: 'original', extra: 'historical' }
  const replace = vi.fn()
  const view = renderHook(
    ({ rows }) => useContentRowEditor<{ value: string }>(rows, replace),
    { initialProps: { rows: [row] } }
  )
  act(() => view.result.current.begin(row))
  const late = view.result.current.apply
  act(() => view.result.current.close())
  act(() => view.result.current.begin(row))
  expect(late({ value: 'late' })).toBe(false)
  expect(replace).not.toHaveBeenCalled()
  const submit = view.result.current.apply
  const newRow = { ...row, id: 3 }
  view.rerender({ rows: [row, newRow] })
  act(() => expect(submit({ value: 'updated' })).toBe(true))
  expect(replace).toHaveBeenLastCalledWith([
    { ...row, value: 'updated' },
    newRow,
  ])
})
