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
import { describe, expect, it } from 'vitest'

import type { StudioModel } from '../../lib/catalog'
import {
  ratioForImage,
  snapImageSettings,
  visibleEditTools,
  visibleImageTabs,
} from '../lib/modes'

function model(name: string): StudioModel {
  return {
    name,
    kind: 'image',
    group: 'default',
    description: '',
    vendor: '',
    requestPriceUSD: null,
  }
}

describe('visibleImageTabs', () => {
  it('shows nothing when the account has no image model', () => {
    expect(visibleImageTabs([])).toEqual([])
  })

  it('shows only Generate for a model that cannot edit or upscale', () => {
    expect(visibleImageTabs([model('dall-e-3')])).toEqual(['generate'])
  })

  it('shows Generate and Edit for a model that accepts masks', () => {
    expect(visibleImageTabs([model('gpt-image-1')])).toEqual([
      'generate',
      'edit',
    ])
  })

  it('shows Upscale once an upscaling model is available', () => {
    expect(
      visibleImageTabs([model('dall-e-3'), model('real-esrgan')])
    ).toContain('upscale')
  })
})

describe('visibleEditTools', () => {
  it('offers every edit tool for a mask-capable model', () => {
    expect(visibleEditTools([model('gpt-image-1')])).toEqual([
      'inpaint',
      'outpaint',
      'remove-background',
      'erase',
    ])
  })

  it('offers no edit tool when no model can edit', () => {
    expect(visibleEditTools([model('dall-e-3')])).toEqual([])
  })
})

describe('snapImageSettings', () => {
  it('moves unsupported values onto ones the model offers', () => {
    // dall-e-3: 1K only, no "auto" size, one image per request.
    const snapped = snapImageSettings('dall-e-3', {
      ratio: 'auto',
      resolution: '4k',
      count: 4,
    })

    expect(snapped).toEqual({ ratio: '1:1', resolution: '1k', count: 1 })
  })

  it('keeps values the model supports', () => {
    const current = { ratio: '16:9', resolution: '2k', count: 3 }

    expect(snapImageSettings('gpt-image-2', current)).toEqual(current)
  })
})

describe('ratioForImage', () => {
  it('prefers auto when the model offers it', () => {
    expect(ratioForImage(['auto', '1:1'], 1920, 1080)).toBe('auto')
  })

  it('picks the offered ratio closest to the picture', () => {
    expect(ratioForImage(['1:1', '9:16', '16:9'], 1920, 1000)).toBe('16:9')
  })
})
