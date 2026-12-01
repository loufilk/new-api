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
  getModelCapability,
  parseSizeDimensions,
} from '@/features/image-generation/lib/model-capabilities'

import type { StudioImageMode } from '../types'

/**
 * What each model can do in the studio.
 *
 * The gateway does not publish per-model feature flags, so the studio keeps
 * its own table keyed by model-name patterns. A feature whose table matches
 * none of the account's models is not shown at all.
 */
export const STUDIO_RATIOS = ['auto', '1:1', '3:4', '4:3', '9:16', '16:9']
export const STUDIO_IMAGE_RESOLUTIONS = ['1k', '2k', '4k']
export const STUDIO_UPSCALE_FACTORS = [2, 4]

const MASK_EDIT_PATTERN = /gpt-image|flux.*(fill|kontext)|inpaint/i
const BACKGROUND_REMOVAL_PATTERN = /gpt-image|rembg|remove-?bg|background/i
const UPSCALE_PATTERN = /upscal|esrgan|super-?res|clarity/i

function ratioValue(ratio: string): number | null {
  const [w, h] = ratio.split(':').map(Number)
  if (!w || !h) return null
  return w / h
}

function resolutionTier(width: number, height: number): string {
  if (Math.max(width, height) <= 1792) return '1k'
  // 2048x2048 and 2560x1440 are sold as 2K; anything larger is 4K.
  return width * height <= 4_500_000 ? '2k' : '4k'
}

type SizedOption = { size: string; ratio: number; tier: string }

function sizedOptions(model: string): SizedOption[] {
  const options: SizedOption[] = []
  for (const size of getModelCapability(model).sizes) {
    const parsed = parseSizeDimensions(size)
    if (!parsed.width || !parsed.height) continue
    options.push({
      size,
      ratio: parsed.width / parsed.height,
      tier: resolutionTier(parsed.width, parsed.height),
    })
  }
  return options
}

function usesRatioSizes(model: string): boolean {
  return getModelCapability(model).sizes.some((size) => size.includes(':'))
}

/** Resolution tiers the model can render, in ascending order. */
export function imageResolutionsFor(model: string): string[] {
  const capability = getModelCapability(model)
  if (capability.resolutions?.length) {
    return STUDIO_IMAGE_RESOLUTIONS.filter((tier) =>
      capability.resolutions?.includes(tier)
    )
  }
  const tiers = new Set(sizedOptions(model).map((option) => option.tier))
  return STUDIO_IMAGE_RESOLUTIONS.filter((tier) => tiers.has(tier))
}

/** Aspect ratios the model can render at the given resolution tier. */
export function imageRatiosFor(model: string, resolution: string): string[] {
  const capability = getModelCapability(model)
  if (usesRatioSizes(model)) {
    return STUDIO_RATIOS.filter((ratio) => capability.sizes.includes(ratio))
  }
  const options = sizedOptions(model).filter(
    (option) => option.tier === resolution
  )
  return STUDIO_RATIOS.filter((ratio) => {
    if (ratio === 'auto') return capability.sizes.includes('auto')
    const target = ratioValue(ratio)
    if (target === null) return false
    // Accept the nearest native size when it is within 15% of the ratio.
    return options.some(
      (option) => Math.abs(option.ratio - target) / target <= 0.15
    )
  })
}

/** Translate the studio's ratio + tier into the model's own size value. */
export function resolveImageSize(
  model: string,
  ratio: string,
  resolution: string
): { size: string; resolution?: string } {
  const capability = getModelCapability(model)
  if (usesRatioSizes(model)) {
    const size = capability.sizes.includes(ratio)
      ? ratio
      : (capability.sizes[0] ?? '')
    return { size, resolution }
  }
  if (ratio === 'auto' && capability.sizes.includes('auto')) {
    return { size: 'auto' }
  }
  const target = ratioValue(ratio) ?? 1
  const inTier = sizedOptions(model).filter(
    (option) => option.tier === resolution
  )
  const candidates = inTier.length > 0 ? inTier : sizedOptions(model)
  let best: SizedOption | null = null
  for (const option of candidates) {
    if (
      !best ||
      Math.abs(option.ratio - target) < Math.abs(best.ratio - target)
    ) {
      best = option
    }
  }
  return { size: best?.size ?? capability.sizes[0] ?? '' }
}

export function imageModelSupports(
  model: string,
  mode: StudioImageMode
): boolean {
  const capability = getModelCapability(model)
  switch (mode) {
    case 'generate':
      return !capability.requiresReferenceImage
    case 'inpaint':
    case 'outpaint':
    case 'erase':
      return capability.maxReferenceImages > 0 && MASK_EDIT_PATTERN.test(model)
    case 'remove-background':
      return (
        capability.maxReferenceImages > 0 &&
        BACKGROUND_REMOVAL_PATTERN.test(model)
      )
    case 'upscale':
      return UPSCALE_PATTERN.test(model)
  }
}

export function imageMaxCount(model: string): number {
  return Math.min(getModelCapability(model).maxN, 4)
}

export function imageMaxReferences(model: string): number {
  return getModelCapability(model).maxReferenceImages
}

export type VideoCapability = {
  durations: number[]
  ratios: string[]
  resolutions: string[]
  audio: boolean
  /** Reference images accepted by image-to-video. 0 means text only. */
  maxReferenceImages: number
  /** Accepts a first and a last frame. */
  frames: boolean
  /** One fixed output size: the request must not carry a size at all. */
  fixedSize: boolean
}

const VIDEO_RULES: { pattern: RegExp; capability: Partial<VideoCapability> }[] =
  [
    {
      pattern: /sora/i,
      capability: {
        durations: [4, 8, 12],
        ratios: ['16:9', '9:16'],
        resolutions: ['720p', '1080p'],
        audio: true,
        frames: false,
      },
    },
    {
      pattern: /veo-3|veo3/i,
      capability: { durations: [4, 6, 8], audio: true },
    },
    { pattern: /veo/i, capability: { durations: [5, 6, 8] } },
    {
      pattern: /grok/i,
      capability: { durations: [6, 8, 10], audio: true, frames: false },
    },
    { pattern: /kling/i, capability: { durations: [5, 10] } },
    {
      pattern: /seedance|doubao|jimeng/i,
      capability: { durations: [5, 10], resolutions: ['720p', '1080p'] },
    },
    {
      pattern: /hailuo|minimax/i,
      capability: {
        durations: [4, 6, 10],
        ratios: ['16:9'],
        resolutions: ['768p'],
        fixedSize: true,
      },
    },
    { pattern: /wan|vidu/i, capability: { durations: [5, 10] } },
  ]

const DEFAULT_VIDEO_CAPABILITY: VideoCapability = {
  durations: [5, 10],
  ratios: ['16:9', '9:16', '1:1', '4:3', '3:4'],
  resolutions: ['720p', '1080p'],
  audio: false,
  maxReferenceImages: 1,
  frames: true,
  fixedSize: false,
}

export function getVideoCapability(model: string): VideoCapability {
  const rule = VIDEO_RULES.find((item) => item.pattern.test(model))
  return { ...DEFAULT_VIDEO_CAPABILITY, ...rule?.capability }
}

/**
 * Pixel size sent with a video request for a ratio and a resolution tier.
 * Undefined for a fixed-size model, which is sent no size.
 */
export function resolveVideoSize(
  capability: VideoCapability,
  ratio: string,
  resolution: string
): string | undefined {
  if (capability.fixedSize) return undefined
  const shortEdge = resolution === '1080p' ? 1080 : 720
  const value = ratioValue(ratio) ?? 16 / 9
  const longEdge = Math.round((shortEdge * Math.max(value, 1 / value)) / 2) * 2
  if (value === 1) return `${shortEdge}x${shortEdge}`
  return value > 1 ? `${longEdge}x${shortEdge}` : `${shortEdge}x${longEdge}`
}
