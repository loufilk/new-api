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
import type { VideoDraft } from '../../stores/draft-store'
import {
  availableVideoTabs,
  modelsForVideoTab,
  resolveVideoSelection,
  snapVideoParameters,
  videoRequestFiles,
} from '../lib/video-options'

function model(name: string): StudioModel {
  return {
    name,
    kind: 'video',
    group: 'default',
    description: '',
    vendor: '',
    requestPriceUSD: null,
  }
}

function draft(change: Partial<VideoDraft> = {}): VideoDraft {
  return {
    tab: 'text',
    prompt: '',
    model: '',
    ratio: '16:9',
    resolution: '720p',
    duration: 5,
    audio: false,
    references: [],
    firstFrame: null,
    lastFrame: null,
    ...change,
  }
}

function draftFile(name: string) {
  return {
    id: name,
    file: new File(['x'], name, { type: 'image/png' }),
    previewUrl: `blob:${name}`,
  }
}

describe('video tab visibility', () => {
  it('hides the frames tab when no model accepts first and last frames', () => {
    expect(availableVideoTabs([model('sora-2')])).toEqual(['text', 'image'])
  })

  it('shows every tab when one model accepts first and last frames', () => {
    expect(availableVideoTabs([model('sora-2'), model('kling-v2')])).toEqual([
      'text',
      'image',
      'frames',
    ])
  })

  it('shows no tab when the account has no video model', () => {
    expect(availableVideoTabs([])).toEqual([])
  })

  it('offers only models that support the tab', () => {
    const models = [model('sora-2'), model('kling-v2')]

    expect(
      modelsForVideoTab(models, 'frames').map((item) => item.name)
    ).toEqual(['kling-v2'])
  })
})

describe('video parameter snapping', () => {
  it('moves unsupported values to the first option of the new model', () => {
    const snapped = snapVideoParameters(
      { duration: 5, ratio: '1:1', resolution: '720p', audio: true },
      'sora-2'
    )

    expect(snapped).toEqual({
      duration: 4,
      ratio: '16:9',
      resolution: '720p',
      audio: true,
    })
  })

  it('turns sound off for a model without audio', () => {
    const snapped = snapVideoParameters(
      { duration: 10, ratio: '9:16', resolution: '1080p', audio: true },
      'kling-v2'
    )

    expect(snapped).toEqual({
      duration: 10,
      ratio: '9:16',
      resolution: '1080p',
      audio: false,
    })
  })

  it('falls back to a supported tab and model when the draft names neither', () => {
    const selection = resolveVideoSelection(
      [model('sora-2')],
      draft({ tab: 'frames', model: 'kling-v2' }),
      []
    )

    expect(selection.tab).toBe('text')
    expect(selection.model?.name).toBe('sora-2')
    expect(selection.duration).toBe(4)
  })

  it('prefers a favourite model when the draft names none that is available', () => {
    const selection = resolveVideoSelection(
      [model('kling-v2'), model('sora-2')],
      draft({ model: 'retired-model' }),
      ['sora-2']
    )

    expect(selection.model?.name).toBe('sora-2')
    expect(selection.duration).toBe(4)
  })

  it('keeps the model of the draft over a favourite one', () => {
    const selection = resolveVideoSelection(
      [model('kling-v2'), model('sora-2')],
      draft({ model: 'kling-v2' }),
      ['sora-2']
    )

    expect(selection.model?.name).toBe('kling-v2')
  })

  it('skips a favourite model that cannot serve the tab', () => {
    const selection = resolveVideoSelection(
      [model('kling-v2'), model('sora-2')],
      draft({ tab: 'frames' }),
      ['sora-2']
    )

    expect(selection.model?.name).toBe('kling-v2')
  })

  it('keeps only as many reference images as the model accepts', () => {
    const selection = resolveVideoSelection(
      [model('kling-v2')],
      draft({ tab: 'image', references: [draftFile('a'), draftFile('b')] }),
      []
    )

    expect(selection.references.map((item) => item.id)).toEqual(['a'])
  })
})

describe('video request files', () => {
  it('sends the first frame before the last frame', () => {
    const state = draft({
      tab: 'frames',
      firstFrame: draftFile('first'),
      lastFrame: draftFile('last'),
    })
    const selection = resolveVideoSelection([model('kling-v2')], state, [])

    expect(
      videoRequestFiles(selection, state)?.map((file) => file.name)
    ).toEqual(['first', 'last'])
  })

  it('is not ready while the last frame is missing', () => {
    const state = draft({ tab: 'frames', firstFrame: draftFile('first') })
    const selection = resolveVideoSelection([model('kling-v2')], state, [])

    expect(videoRequestFiles(selection, state)).toBeNull()
  })
})
