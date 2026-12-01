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
import type { Edge, Node } from '@xyflow/react'

import type {
  StudioCanvasDocument,
  StudioCanvasNode,
  StudioCanvasNodeData,
  StudioCanvasNodeKind,
  StudioTask,
} from '../../types'

export type CanvasFlowNode = Node<StudioCanvasNodeData, StudioCanvasNodeKind>

/** Edge type registered with the canvas: "source is a reference for target". */
export const CANVAS_EDGE_TYPE = 'reference'

/** `dataTransfer` type carrying an asset id dragged from the asset drawer. */
export const CANVAS_ASSET_MIME = 'application/x-studio-asset'

export function toFlowNodes(
  document: StudioCanvasDocument,
  selected?: ReadonlySet<string>
): CanvasFlowNode[] {
  return document.nodes.map((node) => ({
    id: node.id,
    type: node.data.kind,
    position: { x: node.position.x, y: node.position.y },
    data: node.data,
    selected: selected?.has(node.id) ?? false,
  }))
}

export function toFlowEdges(document: StudioCanvasDocument): Edge[] {
  const known = new Set(document.nodes.map((node) => node.id))
  return document.edges
    .filter((edge) => known.has(edge.source) && known.has(edge.target))
    .map((edge) => ({
      id: edge.id,
      source: edge.source,
      target: edge.target,
      type: CANVAS_EDGE_TYPE,
    }))
}

/** Drops everything xyflow adds at runtime (selection, measurements). */
export function toCanvasDocument(
  nodes: CanvasFlowNode[],
  edges: Edge[]
): StudioCanvasDocument {
  return {
    nodes: nodes.map((node) => ({
      id: node.id,
      type: node.data.kind,
      position: { x: node.position.x, y: node.position.y },
      data: node.data,
    })),
    edges: edges.map((edge) => ({
      id: edge.id,
      source: edge.source,
      target: edge.target,
    })),
  }
}

export function sameCanvasDocument(
  a: StudioCanvasDocument,
  b: StudioCanvasDocument
): boolean {
  return a === b || JSON.stringify(a) === JSON.stringify(b)
}

/**
 * Cheap check that an edit left the document alone, e.g. a selection or a
 * measurement: the same nodes in place with the same `data` objects, and the
 * same edges. False does not prove a difference; `sameCanvasDocument` does.
 */
export function canvasDocumentUntouched(
  a: StudioCanvasDocument,
  b: StudioCanvasDocument
): boolean {
  if (a === b) return true
  if (a.nodes.length !== b.nodes.length) return false
  if (a.edges.length !== b.edges.length) return false
  const sameNodes = a.nodes.every((node, index) => {
    const other = b.nodes[index]
    return (
      node.id === other.id &&
      node.data === other.data &&
      node.position.x === other.position.x &&
      node.position.y === other.position.y
    )
  })
  if (!sameNodes) return false
  return a.edges.every((edge, index) => {
    const other = b.edges[index]
    return (
      edge.id === other.id &&
      edge.source === other.source &&
      edge.target === other.target
    )
  })
}

export function createCanvasNode(
  kind: StudioCanvasNodeKind,
  position: { x: number; y: number },
  title: string
): StudioCanvasNode {
  return {
    id: crypto.randomUUID(),
    type: kind,
    position,
    data: {
      kind,
      title,
      text: '',
      model: '',
      ratio: kind === 'video' ? '16:9' : 'auto',
      resolution: kind === 'video' ? '720p' : '1k',
      duration: 5,
      audio: false,
    },
  }
}

/**
 * Puts the first result of every finished task on the node that started it.
 * Returns the same document when nothing changes.
 */
export function attachCanvasTaskResults(
  document: StudioCanvasDocument,
  tasks: StudioTask[]
): StudioCanvasDocument {
  if (!document.nodes.some((node) => node.data.taskId)) return document
  const byId = new Map<string, StudioTask>()
  const retries = new Map<string, StudioTask>()
  for (const task of tasks) {
    // The first match in list order wins, as a scan of the list would find it.
    if (!byId.has(task.id)) byId.set(task.id, task)
    if (task.retryOf && !retries.has(task.retryOf)) {
      retries.set(task.retryOf, task)
    }
  }
  let changed = false
  const nodes = document.nodes.map((node) => {
    if (!node.data.taskId) return node
    // A retry from the Tasks panel is a new task; the node follows it.
    let taskId = node.data.taskId
    for (let retry = retries.get(taskId); retry; retry = retries.get(taskId)) {
      taskId = retry.id
    }
    const task = byId.get(taskId)
    const assetId =
      task?.status === 'succeeded' ? task.assetIds[0] : node.data.assetId
    if (taskId === node.data.taskId && assetId === node.data.assetId) {
      return node
    }
    changed = true
    return { ...node, data: { ...node.data, taskId, assetId } }
  })
  return changed ? { ...document, nodes } : document
}

/**
 * Everything `attachCanvasTaskResults` reads from the tasks. Equal keys mean
 * attaching again cannot change a document, so progress ticks can be skipped.
 */
export function canvasTaskResultsKey(tasks: StudioTask[]): string {
  return tasks
    .map(
      (task) =>
        `${task.id}:${task.status}:${task.retryOf ?? ''}:${task.assetIds[0] ?? ''}`
    )
    .join('|')
}

/** Asset shown on the canvas card: the first image on the canvas, else any media. */
export function pickCanvasCover(
  document: StudioCanvasDocument
): string | undefined {
  const withAsset = document.nodes.filter((node) => node.data.assetId)
  const image = withAsset.find((node) => node.data.kind === 'image')
  return (image ?? withAsset[0])?.data.assetId
}
