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
import { snapImageSettings } from '../../image/lib/modes'
import {
  getVideoCapability,
  imageMaxReferences,
  imageModelSupports,
  imageRatiosFor,
  imageResolutionsFor,
} from '../../lib/capabilities'
import { pickStudioModel } from '../../lib/choices'
import type { StudioCanvasNodeData, StudioRecipe } from '../../types'
import { snapVideoParameters } from '../../video/lib/video-options'

export type CanvasNodeSettings = {
  /** Empty when the account has no model for this kind of node. */
  model: string
  ratio: string
  resolution: string
  duration: number
  audio: boolean
  ratios: string[]
  resolutions: string[]
  /** Empty for image nodes. */
  durations: number[]
  audioSupported: boolean
  maxReferences: number
  /** The model cannot generate from text alone. */
  needsReference: boolean
}

/**
 * What the node will be generated with: the stored choices, moved to the
 * nearest value the available model supports. Without a usable stored model,
 * a favourite one is preferred.
 */
export function resolveCanvasNodeSettings(
  data: StudioCanvasNodeData,
  models: { name: string }[],
  favorites: string[]
): CanvasNodeSettings {
  const model = pickStudioModel(models, data.model, favorites)?.name ?? ''
  if (data.kind === 'video') {
    const capability = getVideoCapability(model)
    return {
      model,
      ...snapVideoParameters(data, model),
      ratios: capability.ratios,
      resolutions: capability.resolutions,
      durations: capability.durations,
      audioSupported: capability.audio,
      maxReferences: capability.maxReferenceImages,
      needsReference: false,
    }
  }
  const resolutions = model ? imageResolutionsFor(model) : []
  const snapped = snapImageSettings(model, {
    ratio: data.ratio,
    resolution: data.resolution,
    count: 1,
  })
  // A model that lists no tiers or ratios keeps what the node stores.
  const resolution =
    resolutions.length > 0 ? snapped.resolution : data.resolution
  const ratios = model ? imageRatiosFor(model, resolution) : []
  return {
    model,
    ratio: ratios.length > 0 ? snapped.ratio : data.ratio,
    resolution,
    duration: data.duration,
    audio: false,
    ratios,
    resolutions,
    durations: [],
    audioSupported: false,
    maxReferences: model ? imageMaxReferences(model) : 0,
    needsReference: model ? !imageModelSupports(model, 'generate') : false,
  }
}

export function buildCanvasRecipe(
  kind: 'image' | 'video',
  settings: CanvasNodeSettings,
  prompt: string,
  hasReferences: boolean
): StudioRecipe {
  if (kind === 'video') {
    return {
      kind: 'video',
      mode: hasReferences ? 'image' : 'text',
      prompt,
      model: settings.model,
      ratio: settings.ratio,
      resolution: settings.resolution,
      duration: settings.duration,
      audio: settings.audio,
    }
  }
  return {
    kind: 'image',
    mode: 'generate',
    prompt,
    model: settings.model,
    ratio: settings.ratio,
    resolution: settings.resolution,
    count: 1,
  }
}
