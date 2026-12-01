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

import { resolveCanvasNodeSettings } from '../lib/node-settings'
import { assembleCanvasPrompt, canvasReferenceAssetIds } from '../lib/prompt'
import { canvasDocument, canvasNode } from './fixtures'

describe('assembleCanvasPrompt', () => {
  it('appends the text of connected text nodes to the node prompt', () => {
    const document = canvasDocument(
      [
        canvasNode('style', { kind: 'text', text: ' watercolor ' }),
        canvasNode('subject', { kind: 'text', text: 'a red fox' }),
        canvasNode('target', { text: 'poster' }),
      ],
      [
        ['style', 'target'],
        ['subject', 'target'],
      ]
    )

    expect(assembleCanvasPrompt(document, 'target')).toBe(
      'poster\nwatercolor\na red fox'
    )
  })

  it('ignores unconnected, downstream and non-text nodes', () => {
    const document = canvasDocument(
      [
        canvasNode('loose', { kind: 'text', text: 'loose' }),
        canvasNode('image', { kind: 'image', text: 'image prompt' }),
        canvasNode('target', { text: '' }),
        canvasNode('after', { kind: 'text', text: 'after' }),
      ],
      [
        ['image', 'target'],
        ['target', 'after'],
      ]
    )

    expect(assembleCanvasPrompt(document, 'target')).toBe('')
  })
})

describe('canvasReferenceAssetIds', () => {
  const document = canvasDocument(
    [
      canvasNode('one', { assetId: 'asset-1' }),
      canvasNode('two', { assetId: 'asset-2' }),
      canvasNode('empty'),
      canvasNode('clip', { kind: 'video', assetId: 'asset-video' }),
      canvasNode('target'),
    ],
    [
      ['one', 'target'],
      ['empty', 'target'],
      ['clip', 'target'],
      ['two', 'target'],
    ]
  )

  it('lists the assets of connected image nodes in connection order', () => {
    expect(canvasReferenceAssetIds(document, 'target', 4)).toEqual([
      'asset-1',
      'asset-2',
    ])
  })

  it('keeps only as many references as the model accepts', () => {
    expect(canvasReferenceAssetIds(document, 'target', 1)).toEqual(['asset-1'])
    expect(canvasReferenceAssetIds(document, 'target', 0)).toEqual([])
  })
})

describe('resolveCanvasNodeSettings', () => {
  it('moves unsupported video values to the first option of the model', () => {
    const node = canvasNode('clip', {
      kind: 'video',
      model: 'sora-2',
      ratio: '1:1',
      duration: 5,
      audio: true,
    })

    const settings = resolveCanvasNodeSettings(
      node.data,
      [{ name: 'sora-2' }],
      []
    )

    expect(settings.ratio).toBe('16:9')
    expect(settings.duration).toBe(4)
    expect(settings.audio).toBe(true)
  })

  it('falls back to the first available model and turns sound off without audio support', () => {
    const node = canvasNode('clip', {
      kind: 'video',
      model: 'retired-model',
      audio: true,
    })

    const settings = resolveCanvasNodeSettings(
      node.data,
      [{ name: 'kling-v2' }],
      []
    )

    expect(settings.model).toBe('kling-v2')
    expect(settings.audioSupported).toBe(false)
    expect(settings.audio).toBe(false)
  })

  it('prefers a favourite model when the node names none that is available', () => {
    const node = canvasNode('clip', { kind: 'video', model: 'retired-model' })

    const settings = resolveCanvasNodeSettings(
      node.data,
      [{ name: 'kling-v2' }, { name: 'sora-2' }],
      ['sora-2']
    )

    expect(settings.model).toBe('sora-2')
  })

  it('keeps the model of the node over a favourite one', () => {
    const node = canvasNode('clip', { kind: 'video', model: 'kling-v2' })

    const settings = resolveCanvasNodeSettings(
      node.data,
      [{ name: 'kling-v2' }, { name: 'sora-2' }],
      ['sora-2']
    )

    expect(settings.model).toBe('kling-v2')
  })

  it('resolves to no model when the account has none', () => {
    const settings = resolveCanvasNodeSettings(canvasNode('image').data, [], [])

    expect(settings.model).toBe('')
  })
})
