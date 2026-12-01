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
import { estimateStudioCost, type StudioModel } from '../../lib/catalog'
import { submitStudioTask } from '../../lib/task-runner'
import { findStudioAsset, readStudioAssetFile } from '../../stores/asset-store'
import type { StudioCanvasDocument, StudioTask } from '../../types'
import { buildCanvasRecipe, type CanvasNodeSettings } from './node-settings'
import { assembleCanvasPrompt, canvasReferenceAssetIds } from './prompt'

/**
 * Generates on an image or video node: its prompt plus connected text, with
 * the connected images as references. The task runner saves the result to
 * Assets with the canvas as its origin.
 */
export async function submitCanvasNodeTask(params: {
  document: StudioCanvasDocument
  nodeId: string
  settings: CanvasNodeSettings
  model: StudioModel
  canvasId: string
  canvasName: string
}): Promise<{ task: StudioTask; unreadable: number } | null> {
  const node = params.document.nodes.find((item) => item.id === params.nodeId)
  if (!node || node.data.kind === 'text') return null
  const files: File[] = []
  let unreadable = 0
  for (const assetId of canvasReferenceAssetIds(
    params.document,
    params.nodeId,
    params.settings.maxReferences
  )) {
    const asset = findStudioAsset(assetId)
    const file =
      asset?.mediaType === 'image' ? await readStudioAssetFile(asset) : null
    if (file) files.push(file)
    else unreadable += 1
  }
  const task = submitStudioTask({
    recipe: buildCanvasRecipe(
      node.data.kind,
      params.settings,
      assembleCanvasPrompt(params.document, params.nodeId),
      files.length > 0
    ),
    origin: {
      page: 'canvas',
      canvasId: params.canvasId,
      canvasName: params.canvasName,
    },
    model: params.model,
    files,
    estimatedCost: estimateStudioCost(params.model, 1),
  })
  return { task, unreadable }
}
