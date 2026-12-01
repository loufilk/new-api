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
import type {
  StudioCanvasDocument,
  StudioCanvasNode,
  StudioCanvasNodeData,
  StudioTask,
} from '../../types'

export function canvasNode(
  id: string,
  data: Partial<StudioCanvasNodeData> = {}
): StudioCanvasNode {
  const kind = data.kind ?? 'image'
  return {
    id,
    type: kind,
    position: { x: 0, y: 0 },
    data: {
      kind,
      title: id,
      text: '',
      model: '',
      ratio: '16:9',
      resolution: '720p',
      duration: 5,
      audio: false,
      ...data,
    },
  }
}

export function canvasDocument(
  nodes: StudioCanvasNode[],
  links: [source: string, target: string][] = []
): StudioCanvasDocument {
  return {
    nodes,
    edges: links.map(([source, target]) => ({
      id: `${source}->${target}`,
      source,
      target,
    })),
  }
}

export function finishedTask(id: string, assetIds: string[]): StudioTask {
  return {
    id,
    recipe: {
      kind: 'image',
      mode: 'generate',
      prompt: '',
      model: 'm',
      ratio: 'auto',
      resolution: '1k',
      count: 1,
    },
    status: 'succeeded',
    origin: { page: 'canvas' },
    assetIds,
    createdAt: 1,
  }
}
