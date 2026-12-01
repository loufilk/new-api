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
import { EdgeChangeset, NodeChangeset } from '@xyflow/react'
import { describe, expect, it } from 'vitest'

import { toCanvasDocument } from '../lib/document'
import {
  canvasEditorReducer,
  createCanvasEditorState,
  type CanvasEditorAction,
  type CanvasEditorState,
} from '../lib/editor-state'
import { canvasDocument, canvasNode, finishedTask } from './fixtures'

function run(
  state: CanvasEditorState,
  ...actions: CanvasEditorAction[]
): CanvasEditorState {
  return actions.reduce(canvasEditorReducer, state)
}

function documentOf(state: CanvasEditorState) {
  return toCanvasDocument(state.nodes, state.edges)
}

describe('canvasEditorReducer', () => {
  it('adds a selected node as one undo step', () => {
    const state = createCanvasEditorState(canvasDocument([]), [])

    const added = run(state, { type: 'add-nodes', nodes: [canvasNode('a')] })

    expect(added.nodes.map((node) => [node.id, node.selected])).toEqual([
      ['a', true],
    ])
    expect(run(added, { type: 'undo' }).nodes).toEqual([])
  })

  it('connects two nodes once and never a node to itself', () => {
    const state = createCanvasEditorState(
      canvasDocument([canvasNode('a'), canvasNode('b')]),
      []
    )

    const connected = run(
      state,
      { type: 'connect', source: 'a', target: 'b' },
      { type: 'connect', source: 'a', target: 'b' },
      { type: 'connect', source: 'a', target: 'a' }
    )

    expect(documentOf(connected).edges).toEqual([
      { id: 'a->b', source: 'a', target: 'b' },
    ])
    expect(connected.history.past).toHaveLength(1)
  })

  it('records typing as a single step when the field commits', () => {
    const state = createCanvasEditorState(canvasDocument([canvasNode('a')]), [])

    const typed = run(
      state,
      { type: 'update-node', id: 'a', patch: { text: 'c' }, commit: false },
      { type: 'update-node', id: 'a', patch: { text: 'cat' }, commit: false },
      { type: 'commit' }
    )

    expect(typed.history.past).toHaveLength(1)
    expect(run(typed, { type: 'undo' }).nodes[0].data.text).toBe('')
  })

  it('keeps uncommitted edits reachable by redo when undo is pressed', () => {
    const state = createCanvasEditorState(canvasDocument([canvasNode('a')]), [])

    const undone = run(
      state,
      { type: 'update-node', id: 'a', patch: { text: 'cat' }, commit: false },
      { type: 'undo' }
    )

    expect(undone.nodes[0].data.text).toBe('')
    expect(run(undone, { type: 'redo' }).nodes[0].data.text).toBe('cat')
  })

  it('removes a node and its edge as one undo step', () => {
    const document = canvasDocument(
      [canvasNode('a'), canvasNode('b')],
      [['a', 'b']]
    )
    const state = createCanvasEditorState(document, [])

    const removed = run(
      state,
      {
        type: 'edges-changed',
        changes: new EdgeChangeset([{ type: 'remove', id: 'a->b' }]),
      },
      {
        type: 'nodes-changed',
        changes: new NodeChangeset([{ type: 'remove', id: 'b' }]),
      },
      { type: 'commit' }
    )

    expect(documentOf(removed)).toEqual(canvasDocument([canvasNode('a')]))
    expect(documentOf(run(removed, { type: 'undo' }))).toEqual(document)
  })

  it('attaches a result that finished while the canvas was closed', () => {
    const state = createCanvasEditorState(
      canvasDocument([canvasNode('a', { taskId: 't1' })]),
      [finishedTask('t1', ['asset-1'])]
    )

    expect(state.nodes[0].data.assetId).toBe('asset-1')
  })

  it('keeps a generation result when undoing and redoing around it', () => {
    const state = createCanvasEditorState(canvasDocument([canvasNode('a')]), [])
    const tasks = [finishedTask('t1', ['asset-1'])]

    const generated = run(
      state,
      { type: 'update-node', id: 'a', patch: { taskId: 't1' }, commit: true },
      { type: 'undo' },
      { type: 'task-results', tasks },
      { type: 'redo' }
    )

    expect(generated.nodes[0].data.assetId).toBe('asset-1')
    expect(
      run(generated, { type: 'undo' }).nodes[0].data.assetId
    ).toBeUndefined()
  })

  it('returns the same state when no task result applies', () => {
    const state = createCanvasEditorState(canvasDocument([canvasNode('a')]), [])

    expect(
      run(state, {
        type: 'task-results',
        tasks: [finishedTask('other', ['asset-9'])],
      })
    ).toBe(state)
  })
})
