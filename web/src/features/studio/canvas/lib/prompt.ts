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
import type { StudioCanvasDocument, StudioCanvasNode } from '../../types'

/** Nodes with an edge into `nodeId`, in the order they were connected. */
function upstreamNodes(
  document: StudioCanvasDocument,
  nodeId: string
): StudioCanvasNode[] {
  const nodes: StudioCanvasNode[] = []
  for (const edge of document.edges) {
    if (edge.target !== nodeId || edge.source === nodeId) continue
    const source = document.nodes.find((node) => node.id === edge.source)
    if (source && !nodes.includes(source)) nodes.push(source)
  }
  return nodes
}

/** The node's own text followed by the text of the text nodes connected to it. */
export function assembleCanvasPrompt(
  document: StudioCanvasDocument,
  nodeId: string
): string {
  const node = document.nodes.find((item) => item.id === nodeId)
  if (!node) return ''
  const upstream = upstreamNodes(document, nodeId)
    .filter((item) => item.data.kind === 'text')
    .map((item) => item.data.text)
  return [node.data.text, ...upstream]
    .map((text) => text.trim())
    .filter(Boolean)
    .join('\n')
}

/** Assets of the connected image nodes, capped at what the model accepts. */
export function canvasReferenceAssetIds(
  document: StudioCanvasDocument,
  nodeId: string,
  limit: number
): string[] {
  const ids: string[] = []
  for (const node of upstreamNodes(document, nodeId)) {
    const assetId = node.data.kind === 'image' ? node.data.assetId : undefined
    if (assetId && !ids.includes(assetId)) ids.push(assetId)
  }
  return ids.slice(0, Math.max(limit, 0))
}
