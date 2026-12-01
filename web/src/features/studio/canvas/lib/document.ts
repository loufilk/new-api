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
  let changed = false
  const nodes = document.nodes.map((node) => {
    if (!node.data.taskId) return node
    // A retry from the Tasks panel is a new task; the node follows it.
    let taskId = node.data.taskId
    for (
      let retry = tasks.find((item) => item.retryOf === taskId);
      retry;
      retry = tasks.find((item) => item.retryOf === taskId)
    ) {
      taskId = retry.id
    }
    const task = tasks.find((item) => item.id === taskId)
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

/** Asset shown on the canvas card: the first image on the canvas, else any media. */
export function pickCanvasCover(
  document: StudioCanvasDocument
): string | undefined {
  const withAsset = document.nodes.filter((node) => node.data.assetId)
  const image = withAsset.find((node) => node.data.kind === 'image')
  return (image ?? withAsset[0])?.data.assetId
}
