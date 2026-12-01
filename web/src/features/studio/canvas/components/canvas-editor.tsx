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
import { useReactFlow } from '@xyflow/react'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { useIsMobile } from '@/hooks/use-mobile'

import { canvasNodeFromAsset } from '../../lib/actions'
import { STUDIO_STORAGE_SAVE_FAILED } from '../../storage/errors'
import { findStudioAsset, useStudioAssetStore } from '../../stores/asset-store'
import { useStudioCanvasStore } from '../../stores/canvas-store'
import type {
  StudioAsset,
  StudioCanvasNode,
  StudioCanvasNodeKind,
} from '../../types'
import { useCanvasEditor } from '../hooks/use-canvas-editor'
import { createCanvasNode } from '../lib/document'
import { CanvasAssetDrawer } from './asset-drawer'
import { CanvasSurface } from './canvas-surface'
import { CanvasToolbar } from './canvas-toolbar'
import { CanvasTopBar } from './canvas-top-bar'
import { CanvasNodePanel } from './node-panel'

const NODE_TITLES: Record<StudioCanvasNodeKind, string> = {
  text: 'Text',
  image: 'Image',
  video: 'Video',
}

/** Rough half size of a node, so new nodes land centred on their point. */
const NODE_OFFSET = { x: 120, y: 90 }

/** One open canvas. Needs a `ReactFlowProvider` above, keyed by the canvas id. */
export function CanvasEditor(props: { canvasId: string }) {
  const { t } = useTranslation()
  const isMobile = useIsMobile()
  const flow = useReactFlow()
  const surface = useRef<HTMLDivElement>(null)
  const [assetsOpen, setAssetsOpen] = useState(false)
  const name = useStudioCanvasStore(
    (state) =>
      state.canvases.find((canvas) => canvas.id === props.canvasId)?.name ?? ''
  )
  const editor = useCanvasEditor(props.canvasId, isMobile)
  const selected = editor.nodes.filter((node) => node.selected)
  const selectedNode =
    selected.length === 1
      ? editor.document.nodes.find((node) => node.id === selected[0].id)
      : undefined

  /** Flow position at the middle of the visible canvas, staggered per node. */
  const centerPosition = (index: number) => {
    const rect = surface.current?.getBoundingClientRect()
    const center = flow.screenToFlowPosition({
      x: (rect?.left ?? 0) + (rect?.width ?? 0) / 2,
      y: (rect?.top ?? 0) + (rect?.height ?? 0) / 2,
    })
    const shift = ((editor.nodes.length + index) % 8) * 24
    return {
      x: center.x - NODE_OFFSET.x + shift,
      y: center.y - NODE_OFFSET.y + shift,
    }
  }

  const addAssets = (
    assets: StudioAsset[],
    position?: { x: number; y: number }
  ) => {
    const nodes: StudioCanvasNode[] = []
    for (const asset of assets) {
      const node = canvasNodeFromAsset(
        asset,
        position ?? centerPosition(nodes.length)
      )
      if (node) nodes.push(node)
    }
    editor.dispatch({ type: 'add-nodes', nodes })
  }

  const upload = async (files: File[]) => {
    const usable = files.filter(
      (file) => file.type.startsWith('image/') || file.type.startsWith('video/')
    )
    if (usable.length < files.length) {
      toast.error(t('Only image and video files can be added.'))
    }
    const assets: StudioAsset[] = []
    try {
      for (const file of usable) {
        assets.push(
          await useStudioAssetStore.getState().addAsset({
            kind: 'material',
            mediaType: file.type.startsWith('video/') ? 'video' : 'image',
            name: file.name,
            blob: file,
          })
        )
      }
    } catch (error) {
      // Storage is full or unreachable: the remaining files would fail too.
      toast.error(
        t(error instanceof Error ? error.message : STUDIO_STORAGE_SAVE_FAILED)
      )
    }
    addAssets(assets)
  }

  return (
    <div className='flex h-full min-h-0 flex-col'>
      <CanvasTopBar
        name={name}
        status={editor.status}
        canUndo={editor.canUndo}
        canRedo={editor.canRedo}
        readOnly={isMobile}
        onRename={(next) =>
          useStudioCanvasStore.getState().renameCanvas(props.canvasId, next)
        }
        onUndo={() => editor.dispatch({ type: 'undo' })}
        onRedo={() => editor.dispatch({ type: 'redo' })}
      />
      {isMobile ? (
        <p
          role='note'
          className='bg-muted text-muted-foreground border-b px-3 py-2 text-sm'
        >
          {t('Canvas editing is available on a computer.')}
        </p>
      ) : null}
      <div className='flex min-h-0 flex-1'>
        {isMobile ? null : (
          <CanvasToolbar
            assetsOpen={assetsOpen}
            onToggleAssets={() => setAssetsOpen(!assetsOpen)}
            onAddNode={(kind) =>
              editor.dispatch({
                type: 'add-nodes',
                nodes: [
                  createCanvasNode(
                    kind,
                    centerPosition(0),
                    t(NODE_TITLES[kind])
                  ),
                ],
              })
            }
            onUpload={(files) => void upload(files)}
          />
        )}
        {assetsOpen && !isMobile ? (
          <CanvasAssetDrawer
            onAdd={(asset) => addAssets([asset])}
            onClose={() => setAssetsOpen(false)}
          />
        ) : null}
        <div ref={surface} className='min-w-0 flex-1'>
          <CanvasSurface
            nodes={editor.nodes}
            edges={editor.edges}
            dispatch={editor.dispatch}
            readOnly={isMobile}
            onDropAsset={(assetId, position) => {
              const asset = findStudioAsset(assetId)
              if (asset) addAssets([asset], position)
            }}
          />
        </div>
        {selectedNode && !isMobile ? (
          <CanvasNodePanel
            key={selectedNode.id}
            node={selectedNode}
            document={editor.document}
            canvasId={props.canvasId}
            canvasName={name}
            onChange={(patch, commit) =>
              editor.dispatch({
                type: 'update-node',
                id: selectedNode.id,
                patch,
                commit,
              })
            }
            onCommit={() => editor.dispatch({ type: 'commit' })}
          />
        ) : null}
      </div>
    </div>
  )
}
