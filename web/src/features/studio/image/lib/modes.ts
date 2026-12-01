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
import {
  imageMaxCount,
  imageModelSupports,
  imageRatiosFor,
  imageResolutionsFor,
} from '../../lib/capabilities'
import type { StudioModel } from '../../lib/catalog'
import type { ImageEditTool, ImageTab } from '../../stores/draft-store'
import type { StudioImageMode } from '../../types'

export const IMAGE_TABS: ImageTab[] = ['generate', 'edit', 'upscale']
export const IMAGE_EDIT_TOOLS: ImageEditTool[] = [
  'inpaint',
  'outpaint',
  'remove-background',
  'erase',
]

export function modelsSupporting(
  models: StudioModel[],
  mode: StudioImageMode
): StudioModel[] {
  return models.filter((model) => imageModelSupports(model.name, mode))
}

/** Edit tools at least one of the account's models can run. */
export function visibleEditTools(models: StudioModel[]): ImageEditTool[] {
  return IMAGE_EDIT_TOOLS.filter(
    (tool) => modelsSupporting(models, tool).length > 0
  )
}

/** Tabs at least one of the account's models can serve. */
export function visibleImageTabs(models: StudioModel[]): ImageTab[] {
  return IMAGE_TABS.filter((tab) => {
    if (tab === 'edit') return visibleEditTools(models).length > 0
    return modelsSupporting(models, tab).length > 0
  })
}

/** The stored choice when it is still offered, else the first offered one. */
export function resolveChoice<T>(stored: T, offered: T[]): T | null {
  if (offered.includes(stored)) return stored
  return offered[0] ?? null
}

/** Stored model when usable, else the first favourite, else the first model. */
export function pickStudioModel(
  models: StudioModel[],
  stored: string,
  favorites: string[]
): StudioModel | null {
  return (
    models.find((model) => model.name === stored) ??
    models.find((model) => favorites.includes(model.name)) ??
    models[0] ??
    null
  )
}

export type ImageSettings = { ratio: string; resolution: string; count: number }

/** Move ratio, resolution and count onto values the model supports. */
export function snapImageSettings(
  model: string,
  current: ImageSettings
): ImageSettings {
  const resolutions = imageResolutionsFor(model)
  const resolution = resolutions.includes(current.resolution)
    ? current.resolution
    : (resolutions[0] ?? '1k')
  const ratios = imageRatiosFor(model, resolution)
  const ratio = ratios.includes(current.ratio)
    ? current.ratio
    : (ratios[0] ?? 'auto')
  const wanted = Number.isFinite(current.count) ? Math.floor(current.count) : 1
  const count = Math.max(1, Math.min(imageMaxCount(model), wanted))
  return { ratio, resolution, count }
}

/**
 * Ratio to request when the output should keep the shape of an input image:
 * `auto` when the model offers it, else the offered ratio closest to the image.
 */
export function ratioForImage(
  ratios: string[],
  width: number,
  height: number
): string {
  if (ratios.includes('auto') || ratios.length === 0) return 'auto'
  const target = width / height
  let best = ratios[0]
  let bestDistance = Number.POSITIVE_INFINITY
  for (const ratio of ratios) {
    const [w, h] = ratio.split(':').map(Number)
    if (!w || !h) continue
    const distance = Math.abs(Math.log(w / h / target))
    if (distance < bestDistance) {
      best = ratio
      bestDistance = distance
    }
  }
  return best
}
