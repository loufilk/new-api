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
import type { Edge, EdgeChangeset, NodeChangeset } from '@xyflow/react'

import type {
  StudioCanvasDocument,
  StudioCanvasNode,
  StudioCanvasNodeData,
  StudioTask,
} from '../../types'
import {
  attachCanvasTaskResults,
  CANVAS_EDGE_TYPE,
  toCanvasDocument,
  toFlowEdges,
  toFlowNodes,
  type CanvasFlowNode,
} from './document'
import {
  createCanvasHistory,
  mapCanvasHistory,
  pushCanvasHistory,
  redoCanvasHistory,
  undoCanvasHistory,
  type CanvasHistory,
} from './history'

export type CanvasEditorState = {
  nodes: CanvasFlowNode[]
  edges: Edge[]
  /** Snapshots recorded by `commit`; live edits run ahead of `present`. */
  history: CanvasHistory
}

export type CanvasEditorAction =
  | { type: 'nodes-changed'; changes: NodeChangeset }
  | { type: 'edges-changed'; changes: EdgeChangeset }
  /** Records the current state as one undo step (drag end, delete, blur). */
  | { type: 'commit' }
  | { type: 'connect'; source: string; target: string }
  | { type: 'add-nodes'; nodes: StudioCanvasNode[] }
  | {
      type: 'update-node'
      id: string
      patch: Partial<StudioCanvasNodeData>
      commit: boolean
    }
  | { type: 'undo' }
  | { type: 'redo' }
  | { type: 'task-results'; tasks: StudioTask[] }

export function createCanvasEditorState(
  document: StudioCanvasDocument,
  tasks: StudioTask[]
): CanvasEditorState {
  // Tasks may have finished while the canvas was closed.
  const current = attachCanvasTaskResults(document, tasks)
  return {
    nodes: toFlowNodes(current),
    edges: toFlowEdges(current),
    history: createCanvasHistory(current),
  }
}

function commit(state: CanvasEditorState): CanvasEditorState {
  const history = pushCanvasHistory(
    state.history,
    toCanvasDocument(state.nodes, state.edges)
  )
  return history === state.history ? state : { ...state, history }
}

function restore(
  state: CanvasEditorState,
  history: CanvasHistory
): CanvasEditorState {
  if (history === state.history) return state
  const selected = new Set(
    state.nodes.filter((node) => node.selected).map((node) => node.id)
  )
  return {
    nodes: toFlowNodes(history.present, selected),
    edges: toFlowEdges(history.present),
    history,
  }
}

export function canvasEditorReducer(
  state: CanvasEditorState,
  action: CanvasEditorAction
): CanvasEditorState {
  switch (action.type) {
    case 'nodes-changed':
      return {
        ...state,
        // Nodes only enter through this reducer, so they keep the canvas type.
        nodes: action.changes.applyTo(state.nodes) as CanvasFlowNode[],
      }
    case 'edges-changed':
      return { ...state, edges: action.changes.applyTo(state.edges) }
    case 'commit':
      return commit(state)
    case 'connect': {
      const duplicate = state.edges.some(
        (edge) => edge.source === action.source && edge.target === action.target
      )
      if (duplicate || action.source === action.target) return state
      const edge: Edge = {
        id: `${action.source}->${action.target}`,
        source: action.source,
        target: action.target,
        type: CANVAS_EDGE_TYPE,
      }
      return commit({ ...state, edges: [...state.edges, edge] })
    }
    case 'add-nodes': {
      if (action.nodes.length === 0) return state
      const added = new Set(action.nodes.map((node) => node.id))
      const nodes = [
        ...state.nodes.map((node) =>
          node.selected ? { ...node, selected: false } : node
        ),
        ...toFlowNodes({ nodes: action.nodes, edges: [] }, added),
      ]
      return commit({ ...state, nodes })
    }
    case 'update-node': {
      const next = {
        ...state,
        nodes: state.nodes.map((node) =>
          node.id === action.id
            ? { ...node, data: { ...node.data, ...action.patch } }
            : node
        ),
      }
      return action.commit ? commit(next) : next
    }
    case 'undo': {
      // Uncommitted edits become a step of their own, so undo never drops them.
      const committed = commit(state)
      return restore(committed, undoCanvasHistory(committed.history))
    }
    case 'redo': {
      const committed = commit(state)
      return restore(committed, redoCanvasHistory(committed.history))
    }
    case 'task-results': {
      const history = mapCanvasHistory(state.history, (document) =>
        attachCanvasTaskResults(document, action.tasks)
      )
      const current = toCanvasDocument(state.nodes, state.edges)
      const attached = attachCanvasTaskResults(current, action.tasks)
      if (history === state.history && attached === current) return state
      const data = new Map(attached.nodes.map((node) => [node.id, node.data]))
      return {
        ...state,
        history,
        nodes: state.nodes.map((node) => {
          const next = data.get(node.id)
          return next && next !== node.data ? { ...node, data: next } : node
        }),
      }
    }
  }
}
