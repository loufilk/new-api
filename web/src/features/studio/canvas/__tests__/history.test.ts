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

import {
  CANVAS_HISTORY_LIMIT,
  createCanvasHistory,
  mapCanvasHistory,
  pushCanvasHistory,
  redoCanvasHistory,
  undoCanvasHistory,
} from '../lib/history'
import { canvasDocument, canvasNode } from './fixtures'

const empty = canvasDocument([])
const one = canvasDocument([canvasNode('a')])
const two = canvasDocument([canvasNode('a'), canvasNode('b')])

describe('canvas history', () => {
  it('returns to the previous document when a change is undone', () => {
    const history = undoCanvasHistory(
      pushCanvasHistory(createCanvasHistory(empty), one)
    )

    expect(history.present).toBe(empty)
    expect(history.future).toEqual([one])
  })

  it('restores the undone document when it is redone', () => {
    const undone = undoCanvasHistory(
      pushCanvasHistory(createCanvasHistory(empty), one)
    )

    const history = redoCanvasHistory(undone)

    expect(history.present).toBe(one)
    expect(history.past).toEqual([empty])
    expect(history.future).toEqual([])
  })

  it('discards the redo steps when a new change follows an undo', () => {
    const undone = undoCanvasHistory(
      pushCanvasHistory(createCanvasHistory(empty), one)
    )

    const history = pushCanvasHistory(undone, two)

    expect(history.future).toEqual([])
    expect(redoCanvasHistory(history)).toBe(history)
  })

  it('keeps the same history when there is nothing to undo or redo', () => {
    const history = createCanvasHistory(empty)

    expect(undoCanvasHistory(history)).toBe(history)
    expect(redoCanvasHistory(history)).toBe(history)
  })

  it('records no step when the pushed document equals the present one', () => {
    const history = pushCanvasHistory(createCanvasHistory(empty), one)

    expect(pushCanvasHistory(history, canvasDocument([canvasNode('a')]))).toBe(
      history
    )
  })

  it('drops the oldest steps once the limit is exceeded', () => {
    let history = createCanvasHistory(empty)
    for (let index = 0; index < CANVAS_HISTORY_LIMIT + 5; index += 1) {
      history = pushCanvasHistory(
        history,
        canvasDocument([canvasNode(`node-${index}`)])
      )
    }

    expect(history.past).toHaveLength(CANVAS_HISTORY_LIMIT)
    expect(history.past[0].nodes[0].id).toBe('node-4')
  })

  it('applies a mapped change to past, present and future snapshots', () => {
    const undone = undoCanvasHistory(
      pushCanvasHistory(pushCanvasHistory(createCanvasHistory(empty), one), two)
    )

    const history = mapCanvasHistory(undone, (document) =>
      document.nodes.length === 0 ? document : { ...document, edges: [] }
    )

    expect(history.past[0]).toBe(empty)
    expect(history.present).not.toBe(one)
    expect(history.future[0]).not.toBe(two)
    expect(mapCanvasHistory(undone, (document) => document)).toBe(undone)
  })
})
