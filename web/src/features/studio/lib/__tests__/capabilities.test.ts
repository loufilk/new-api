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
import { describe, expect, test } from 'vitest'

import {
  getVideoCapability,
  imageModelSupports,
  imageRatiosFor,
  imageResolutionsFor,
  resolveImageSize,
  resolveVideoSize,
} from '../capabilities'

describe('image sizing', () => {
  test('a pixel-size model offers only the tiers it has sizes for', () => {
    expect(imageResolutionsFor('gpt-image-1')).toEqual(['1k'])
    expect(imageResolutionsFor('gpt-image-2')).toEqual(['1k', '2k', '4k'])
  })

  test('a ratio-based model offers its declared resolutions', () => {
    expect(imageResolutionsFor('grok-imagine-image')).toEqual(['1k', '2k'])
  })

  test('ratios without a close native size are not offered', () => {
    const ratios = imageRatiosFor('gpt-image-1', '1k')
    expect(ratios).toContain('auto')
    expect(ratios).toContain('1:1')
    // 1536x1024 is 3:2: close to 4:3, too far from 16:9.
    expect(ratios).toContain('4:3')
    expect(ratios).not.toContain('16:9')
  })

  test('the chosen ratio and tier resolve to the nearest native size', () => {
    expect(resolveImageSize('gpt-image-2', '16:9', '4k')).toEqual({
      size: '3840x2160',
    })
    expect(resolveImageSize('gpt-image-2', '9:16', '2k')).toEqual({
      size: '1440x2560',
    })
    expect(resolveImageSize('gpt-image-1', 'auto', '1k')).toEqual({
      size: 'auto',
    })
  })

  test('Gemini image models offer 1K, 2K and 4K, each sized inside its billing tier', () => {
    for (const model of ['nano-banana-2', 'nano-banana-pro']) {
      expect(imageResolutionsFor(model)).toEqual(['1k', '2k', '4k'])
      expect(imageRatiosFor(model, '2k')).toEqual([
        '1:1',
        '3:4',
        '4:3',
        '9:16',
        '16:9',
      ])
    }
    const pixels = (size: string) => {
      const [width, height] = size.split('x').map(Number)
      return width * height
    }
    // The upstream bills by pixel count: up to 1024x1024 is 1K, above
    // 2048x2048 is 4K, anything between is 2K.
    for (const ratio of ['1:1', '3:4', '4:3', '9:16', '16:9']) {
      const small = resolveImageSize('nano-banana-2', ratio, '1k').size
      const medium = resolveImageSize('nano-banana-2', ratio, '2k').size
      const large = resolveImageSize('nano-banana-2', ratio, '4k').size
      expect(pixels(small)).toBeLessThanOrEqual(1024 * 1024)
      expect(pixels(medium)).toBeGreaterThan(1024 * 1024)
      expect(pixels(medium)).toBeLessThanOrEqual(2048 * 2048)
      expect(pixels(large)).toBeGreaterThan(2048 * 2048)
    }
    expect(resolveImageSize('nano-banana-pro', '16:9', '4k')).toEqual({
      size: '5120x2880',
    })
  })

  test('a ratio-based model keeps the ratio and passes the resolution', () => {
    expect(resolveImageSize('grok-imagine-image', '16:9', '2k')).toEqual({
      size: '16:9',
      resolution: '2k',
    })
  })

  test('an unsupported tier falls back to a size the model does have', () => {
    expect(resolveImageSize('gpt-image-1', '1:1', '4k')).toEqual({
      size: '1024x1024',
    })
  })
})

describe('image feature gating', () => {
  test('mask editing needs a model that accepts images and masks', () => {
    expect(imageModelSupports('gpt-image-1', 'inpaint')).toBe(true)
    expect(imageModelSupports('dall-e-3', 'inpaint')).toBe(false)
    expect(imageModelSupports('grok-imagine-image', 'erase')).toBe(false)
  })

  test('upscaling is off unless a model is an upscaler', () => {
    expect(imageModelSupports('gpt-image-1', 'upscale')).toBe(false)
    expect(imageModelSupports('real-esrgan-4x', 'upscale')).toBe(true)
  })

  test('an edit-only model is not offered for plain generation', () => {
    expect(imageModelSupports('grok-imagine-image-edit', 'generate')).toBe(
      false
    )
  })
})

describe('video capability', () => {
  test('sound is only reported for models that produce audio', () => {
    expect(getVideoCapability('sora-2').audio).toBe(true)
    expect(getVideoCapability('kling-v2').audio).toBe(false)
  })

  test('unknown models get the conservative default', () => {
    const capability = getVideoCapability('some-new-video-model')
    expect(capability.durations).toEqual([5, 10])
    expect(capability.frames).toBe(true)
  })

  test('ratio and tier become an even pixel size', () => {
    const capability = getVideoCapability('sora-2')
    expect(resolveVideoSize(capability, '16:9', '720p')).toBe('1280x720')
    expect(resolveVideoSize(capability, '9:16', '1080p')).toBe('1080x1920')
    expect(resolveVideoSize(capability, '1:1', '720p')).toBe('720x720')
    expect(resolveVideoSize(capability, '4:3', '720p')).toBe('960x720')
  })

  test('a model with one fixed output size is sent no size', () => {
    const capability = getVideoCapability('minimax-h3')
    expect(capability.fixedSize).toBe(true)
    expect(
      resolveVideoSize(capability, '16:9', capability.resolutions[0])
    ).toBeUndefined()
  })
})
