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
import { useReactFlow, type Edge as FlowEdge } from '@xyflow/react'
import type { Dispatch, DragEvent } from 'react'

import { Canvas } from '@/components/ai-elements/canvas'
import { Connection } from '@/components/ai-elements/connection'
import { Edge } from '@/components/ai-elements/edge'

import {
  CANVAS_ASSET_MIME,
  CANVAS_EDGE_TYPE,
  type CanvasFlowNode,
} from '../lib/document'
import type { CanvasEditorAction } from '../lib/editor-state'
import { CanvasNode } from './canvas-node'

const nodeTypes = { text: CanvasNode, image: CanvasNode, video: CanvasNode }
const edgeTypes = { [CANVAS_EDGE_TYPE]: Edge.Animated }
const fitViewOptions = { maxZoom: 1, padding: 0.2 }

type CanvasSurfaceProps = {
  nodes: CanvasFlowNode[]
  edges: FlowEdge[]
  dispatch: Dispatch<CanvasEditorAction>
  /** View only: nothing can be moved, connected, selected or deleted. */
  readOnly: boolean
  onDropAsset: (assetId: string, position: { x: number; y: number }) => void
}

export function CanvasSurface(props: CanvasSurfaceProps) {
  const flow = useReactFlow()
  const commit = () => props.dispatch({ type: 'commit' })

  const onDragOver = (event: DragEvent) => {
    if (props.readOnly) return
    if (!event.dataTransfer.types.includes(CANVAS_ASSET_MIME)) return
    event.preventDefault()
    event.dataTransfer.dropEffect = 'copy'
  }

  const onDrop = (event: DragEvent) => {
    const assetId = event.dataTransfer.getData(CANVAS_ASSET_MIME)
    if (props.readOnly || !assetId) return
    event.preventDefault()
    props.onDropAsset(
      assetId,
      flow.screenToFlowPosition({ x: event.clientX, y: event.clientY })
    )
  }

  // A minimap (`<MiniMap />` as a child of Canvas) and image/JSON export
  // (a button next to Controls) are left out of this version on purpose.
  return (
    <Canvas
      nodes={props.nodes}
      edges={props.edges}
      nodeTypes={nodeTypes}
      edgeTypes={edgeTypes}
      connectionLineComponent={Connection}
      fitViewOptions={fitViewOptions}
      minZoom={0.2}
      nodesDraggable={!props.readOnly}
      nodesConnectable={!props.readOnly}
      elementsSelectable={!props.readOnly}
      // Touch screens pan with one finger; a pointer drags a selection box.
      panOnDrag={props.readOnly}
      selectionOnDrag={!props.readOnly}
      deleteKeyCode={props.readOnly ? null : ['Backspace', 'Delete']}
      onNodesChange={(changes) =>
        props.dispatch({ type: 'nodes-changed', changes })
      }
      onEdgesChange={(changes) =>
        props.dispatch({ type: 'edges-changed', changes })
      }
      onConnect={(connection) =>
        props.dispatch({
          type: 'connect',
          source: connection.source,
          target: connection.target,
        })
      }
      // Dragging and deleting arrive as many small changes; one undo step each.
      onNodeDragStop={commit}
      onSelectionDragStop={commit}
      onDelete={commit}
      onDragOver={onDragOver}
      onDrop={onDrop}
    />
  )
}
