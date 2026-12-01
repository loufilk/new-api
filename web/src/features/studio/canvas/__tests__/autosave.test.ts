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
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { resetStudioMemoryStorage } from '../../storage/studio-db'
import { useStudioCanvasStore } from '../../stores/canvas-store'
import { useStudioTaskStore } from '../../stores/task-store'
import { useCanvasEditor } from '../hooks/use-canvas-editor'
import { canvasDocument, canvasNode, finishedTask } from './fixtures'

function storedCanvas(id: string) {
  return useStudioCanvasStore
    .getState()
    .canvases.find((canvas) => canvas.id === id)
}

describe('useCanvasEditor', () => {
  let canvasId = ''

  beforeEach(() => {
    vi.useFakeTimers()
    resetStudioMemoryStorage()
    useStudioTaskStore.setState({ ownerId: 1, hydrated: true, tasks: [] })
    useStudioCanvasStore.setState({ ownerId: 1, hydrated: true, canvases: [] })
    canvasId = useStudioCanvasStore.getState().createCanvas({
      name: 'Storyboard',
      document: canvasDocument([canvasNode('a', { taskId: 't1' })]),
    }).id
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('saves a change after the debounce and then reports Saved', async () => {
    const { result } = renderHook(() => useCanvasEditor(canvasId, false))
    expect(result.current.status).toBe('saved')

    act(() =>
      result.current.dispatch({
        type: 'update-node',
        id: 'a',
        patch: { text: 'a fox' },
        commit: true,
      })
    )
    expect(result.current.status).toBe('saving')
    await act(() => vi.advanceTimersByTimeAsync(500))
    expect(storedCanvas(canvasId)?.document.nodes[0].data.text).toBe('')

    await act(() => vi.advanceTimersByTimeAsync(400))

    expect(storedCanvas(canvasId)?.document.nodes[0].data.text).toBe('a fox')
    expect(result.current.status).toBe('saved')
  })

  it('saves a pending change when the editor unmounts inside the debounce', () => {
    const { result, unmount } = renderHook(() =>
      useCanvasEditor(canvasId, false)
    )
    act(() =>
      result.current.dispatch({
        type: 'update-node',
        id: 'a',
        patch: { text: 'a fox' },
        commit: true,
      })
    )

    unmount()

    expect(storedCanvas(canvasId)?.document.nodes[0].data.text).toBe('a fox')
  })

  it('puts a finished task on its node and makes the result the cover', async () => {
    const { result } = renderHook(() => useCanvasEditor(canvasId, false))

    act(() =>
      useStudioTaskStore.setState({ tasks: [finishedTask('t1', ['asset-1'])] })
    )
    await act(() => vi.advanceTimersByTimeAsync(900))

    expect(result.current.document.nodes[0].data.assetId).toBe('asset-1')
    expect(storedCanvas(canvasId)?.coverAssetId).toBe('asset-1')
  })

  it('undoes the last step when Ctrl+Z is pressed outside a text field', () => {
    const { result } = renderHook(() => useCanvasEditor(canvasId, false))
    act(() =>
      result.current.dispatch({
        type: 'add-nodes',
        nodes: [canvasNode('b')],
      })
    )

    act(() => {
      window.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'z', ctrlKey: true })
      )
    })
    expect(result.current.document.nodes.map((node) => node.id)).toEqual(['a'])
    expect(result.current.canRedo).toBe(true)

    act(() => {
      window.dispatchEvent(
        new KeyboardEvent('keydown', {
          key: 'z',
          ctrlKey: true,
          shiftKey: true,
        })
      )
    })
    expect(result.current.document.nodes.map((node) => node.id)).toEqual([
      'a',
      'b',
    ])
  })

  it('ignores the undo shortcut in view-only mode', () => {
    const { result } = renderHook(() => useCanvasEditor(canvasId, true))
    act(() =>
      result.current.dispatch({ type: 'add-nodes', nodes: [canvasNode('b')] })
    )

    act(() => {
      window.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'z', metaKey: true })
      )
    })

    expect(result.current.document.nodes).toHaveLength(2)
  })
})
