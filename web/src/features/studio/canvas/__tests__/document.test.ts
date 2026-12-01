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
  attachCanvasTaskResults,
  pickCanvasCover,
  toCanvasDocument,
  toFlowEdges,
  toFlowNodes,
} from '../lib/document'
import { canvasDocument, canvasNode, finishedTask } from './fixtures'

describe('canvas document conversion', () => {
  it('returns the same document after a round trip through xyflow elements', () => {
    const document = canvasDocument(
      [
        canvasNode('text', { kind: 'text', text: 'a cat' }),
        canvasNode('image'),
      ],
      [['text', 'image']]
    )

    const nodes = toFlowNodes(document, new Set(['image']))
    const result = toCanvasDocument(nodes, toFlowEdges(document))

    expect(result).toEqual(document)
    expect(nodes.map((node) => node.selected)).toEqual([false, true])
  })

  it('leaves runtime fields added by xyflow out of the document', () => {
    const [node] = toFlowNodes(canvasDocument([canvasNode('a')]))

    const result = toCanvasDocument(
      [{ ...node, selected: true, dragging: true, width: 240 }],
      []
    )

    expect(Object.keys(result.nodes[0]).sort()).toEqual([
      'data',
      'id',
      'position',
      'type',
    ])
  })

  it('drops an edge whose node no longer exists', () => {
    const document = canvasDocument([canvasNode('a')], [['a', 'gone']])

    expect(toFlowEdges(document)).toEqual([])
  })
})

describe('attachCanvasTaskResults', () => {
  it('puts the first result of a finished task on the node that started it', () => {
    const document = canvasDocument([
      canvasNode('a', { taskId: 't1' }),
      canvasNode('b'),
    ])

    const result = attachCanvasTaskResults(document, [
      finishedTask('t1', ['asset-1', 'asset-2']),
    ])

    expect(result.nodes[0].data.assetId).toBe('asset-1')
    expect(result.nodes[1]).toBe(document.nodes[1])
  })

  it('follows a retry from the Tasks panel to the node that started the original task', () => {
    const document = canvasDocument([canvasNode('a', { taskId: 't1' })])

    const result = attachCanvasTaskResults(document, [
      { ...finishedTask('t2', ['asset-9']), retryOf: 't1' },
      { ...finishedTask('t1', []), status: 'failed' },
    ])

    expect(result.nodes[0].data).toMatchObject({
      taskId: 't2',
      assetId: 'asset-9',
    })
  })

  it('returns the same document when the task is still running', () => {
    const document = canvasDocument([canvasNode('a', { taskId: 't1' })])

    const result = attachCanvasTaskResults(document, [
      { ...finishedTask('t1', []), status: 'running' },
    ])

    expect(result).toBe(document)
  })

  it('returns the same document when the result is already attached', () => {
    const document = canvasDocument([
      canvasNode('a', { taskId: 't1', assetId: 'asset-1' }),
    ])

    expect(
      attachCanvasTaskResults(document, [finishedTask('t1', ['asset-1'])])
    ).toBe(document)
  })
})

describe('pickCanvasCover', () => {
  it('prefers an image over an earlier video', () => {
    const document = canvasDocument([
      canvasNode('v', { kind: 'video', assetId: 'video-asset' }),
      canvasNode('i', { kind: 'image', assetId: 'image-asset' }),
    ])

    expect(pickCanvasCover(document)).toBe('image-asset')
  })

  it('returns nothing for a canvas without media', () => {
    expect(pickCanvasCover(canvasDocument([canvasNode('a')]))).toBeUndefined()
  })
})
