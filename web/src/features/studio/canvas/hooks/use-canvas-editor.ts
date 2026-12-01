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
import { useEffect, useMemo, useReducer, useRef, useState } from 'react'

import { useStudioCanvasStore } from '../../stores/canvas-store'
import { useStudioTaskStore } from '../../stores/task-store'
import type { StudioCanvasDocument } from '../../types'
import {
  canvasDocumentUntouched,
  canvasTaskResultsKey,
  pickCanvasCover,
  toCanvasDocument,
} from '../lib/document'
import {
  canvasEditorReducer,
  createCanvasEditorState,
  type CanvasEditorState,
} from '../lib/editor-state'

export type CanvasSaveStatus = 'saving' | 'saved' | 'error'

const AUTOSAVE_DELAY_MS = 800
const EMPTY_DOCUMENT: StudioCanvasDocument = { nodes: [], edges: [] }

function storedDocument(canvasId: string): StudioCanvasDocument {
  const canvas = useStudioCanvasStore
    .getState()
    .canvases.find((item) => item.id === canvasId)
  return canvas?.document ?? EMPTY_DOCUMENT
}

function initialState(canvasId: string): CanvasEditorState {
  return createCanvasEditorState(
    storedDocument(canvasId),
    useStudioTaskStore.getState().tasks
  )
}

function saveCanvasDocument(
  canvasId: string,
  document: StudioCanvasDocument
): Promise<void> {
  const store = useStudioCanvasStore.getState()
  const canvas = store.canvases.find((item) => item.id === canvasId)
  // The first result becomes the cover; an existing cover is kept.
  const cover = canvas?.coverAssetId ? undefined : pickCanvasCover(document)
  return store.saveDocument(canvasId, document, cover)
}

function isTextEntry(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false
  return (
    target.isContentEditable ||
    target.tagName === 'INPUT' ||
    target.tagName === 'TEXTAREA'
  )
}

/**
 * State of one open canvas: xyflow nodes and edges, the undo history, the
 * debounced autosave and the link from finished tasks back to their nodes.
 * The canvas is read once, so remount the owner when the id changes.
 */
export function useCanvasEditor(canvasId: string, readOnly: boolean) {
  const [state, dispatch] = useReducer(
    canvasEditorReducer,
    canvasId,
    initialState
  )
  const document = useMemo(
    () => toCanvasDocument(state.nodes, state.edges),
    [state.nodes, state.edges]
  )
  // The stored form of the document, serialized only when a save is due.
  const [stored] = useState(() => JSON.stringify(storedDocument(canvasId)))
  const saved = useRef(stored)
  // The document last known to match `saved`. Null when results that arrived
  // while the canvas was closed still have to be saved.
  const [settled, setSettled] = useState(() =>
    JSON.stringify(document) === stored ? document : null
  )
  const [failed, setFailed] = useState(false)
  // Drag frames and selections arrive far more often than saves: they are
  // told apart from edits by reference, and compared in full after the debounce.
  const dirty = settled === null || !canvasDocumentUntouched(document, settled)

  useEffect(() => {
    if (!dirty) return
    const timer = window.setTimeout(() => {
      const serialized = JSON.stringify(document)
      if (serialized === saved.current) {
        setSettled(document)
        return
      }
      saveCanvasDocument(canvasId, document)
        .then(() => {
          saved.current = serialized
          setSettled(document)
          setFailed(false)
        })
        .catch(() => setFailed(true))
    }, AUTOSAVE_DELAY_MS)
    return () => window.clearTimeout(timer)
  }, [canvasId, dirty, document])

  // Leaving the page inside the debounce window must not lose the last edit.
  const latest = useRef({ document, dirty })
  useEffect(() => {
    latest.current = { document, dirty }
  }, [document, dirty])
  useEffect(
    () => () => {
      if (!latest.current.dirty) return
      if (JSON.stringify(latest.current.document) === saved.current) return
      void saveCanvasDocument(canvasId, latest.current.document).catch(
        () => undefined
      )
    },
    [canvasId]
  )

  useEffect(() => {
    // Heartbeats and progress ticks change the store without changing what a
    // node shows; the first change after mounting is always applied.
    let applied = ''
    return useStudioTaskStore.subscribe((store) => {
      const key = canvasTaskResultsKey(store.tasks)
      if (key === applied) return
      applied = key
      dispatch({ type: 'task-results', tasks: store.tasks })
    })
  }, [])

  useEffect(() => {
    if (readOnly) return
    const onKeyDown = (event: KeyboardEvent) => {
      if (!(event.ctrlKey || event.metaKey) || event.altKey) return
      // Text fields keep their own undo.
      if (isTextEntry(event.target)) return
      const key = event.key.toLowerCase()
      if (key !== 'z' && key !== 'y') return
      event.preventDefault()
      dispatch({ type: key === 'y' || event.shiftKey ? 'redo' : 'undo' })
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [readOnly])

  let status: CanvasSaveStatus = 'saved'
  if (dirty) status = failed ? 'error' : 'saving'

  return {
    nodes: state.nodes,
    edges: state.edges,
    document,
    dispatch,
    status,
    canUndo: state.history.past.length > 0,
    canRedo: state.history.future.length > 0,
  }
}
