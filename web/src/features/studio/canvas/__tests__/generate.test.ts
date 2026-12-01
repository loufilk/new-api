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
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { StudioModel } from '../../lib/catalog'
import { resetStudioMemoryStorage } from '../../storage/studio-db'
import { useStudioAssetStore } from '../../stores/asset-store'
import { submitCanvasNodeTask } from '../lib/generate'
import { resolveCanvasNodeSettings } from '../lib/node-settings'
import { canvasDocument, canvasNode } from './fixtures'

const mocks = vi.hoisted(() => ({ submit: vi.fn() }))

vi.mock('../../lib/task-runner', () => ({ submitStudioTask: mocks.submit }))

const model: StudioModel = {
  name: 'kling-v2',
  kind: 'video',
  group: 'default',
  description: '',
  vendor: '',
  requestPriceUSD: null,
}

async function addImageAsset(url: string): Promise<string> {
  const asset = await useStudioAssetStore
    .getState()
    .addAsset({ kind: 'material', mediaType: 'image', name: 'ref.png', url })
  return asset.id
}

describe('submitCanvasNodeTask', () => {
  beforeEach(() => {
    resetStudioMemoryStorage()
    useStudioAssetStore.setState({ ownerId: 1, hydrated: true, assets: [] })
    mocks.submit.mockReset()
    mocks.submit.mockImplementation((params) => ({ id: 'task-1', ...params }))
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('submits the assembled prompt and connected images with the canvas as origin', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async () =>
      Response.json({}, { headers: { 'Content-Type': 'image/png' } })
    )
    const first = await addImageAsset('https://example.test/1.png')
    const second = await addImageAsset('https://example.test/2.png')
    const document = canvasDocument(
      [
        canvasNode('style', { kind: 'text', text: 'slow motion' }),
        canvasNode('one', { assetId: first }),
        canvasNode('two', { assetId: second }),
        canvasNode('clip', { kind: 'video', text: 'a fox runs' }),
      ],
      [
        ['style', 'clip'],
        ['one', 'clip'],
        ['two', 'clip'],
      ]
    )
    const settings = resolveCanvasNodeSettings(document.nodes[3].data, [
      model.name,
    ])

    const result = await submitCanvasNodeTask({
      document,
      nodeId: 'clip',
      settings,
      model,
      canvasId: 'canvas-1',
      canvasName: 'Storyboard',
    })

    expect(result?.task.id).toBe('task-1')
    expect(result?.unreadable).toBe(0)
    const params = mocks.submit.mock.calls[0][0]
    expect(params.recipe).toMatchObject({
      kind: 'video',
      mode: 'image',
      prompt: 'a fox runs\nslow motion',
      model: 'kling-v2',
    })
    expect(params.origin).toEqual({
      page: 'canvas',
      canvasId: 'canvas-1',
      canvasName: 'Storyboard',
    })
    // The model accepts a single reference image.
    expect(params.files).toHaveLength(settings.maxReferences)
    expect(params.files[0].name).toBe('ref.png')
    expect(params.model).toBe(model)
  })

  it('submits as text-to-video and reports the image when it cannot be read', async () => {
    vi.spyOn(globalThis, 'fetch').mockRejectedValue(new Error('offline'))
    const assetId = await addImageAsset('https://example.test/gone.png')
    const document = canvasDocument(
      [
        canvasNode('one', { assetId }),
        canvasNode('clip', { kind: 'video', text: 'a fox runs' }),
      ],
      [['one', 'clip']]
    )

    const result = await submitCanvasNodeTask({
      document,
      nodeId: 'clip',
      settings: resolveCanvasNodeSettings(document.nodes[1].data, [model.name]),
      model,
      canvasId: 'canvas-1',
      canvasName: 'Storyboard',
    })

    expect(result?.unreadable).toBe(1)
    expect(mocks.submit.mock.calls[0][0].recipe.mode).toBe('text')
    expect(mocks.submit.mock.calls[0][0].files).toEqual([])
  })

  it('submits nothing for a text node', async () => {
    const document = canvasDocument([canvasNode('note', { kind: 'text' })])

    const result = await submitCanvasNodeTask({
      document,
      nodeId: 'note',
      settings: resolveCanvasNodeSettings(document.nodes[0].data, []),
      model,
      canvasId: 'canvas-1',
      canvasName: 'Storyboard',
    })

    expect(result).toBeNull()
    expect(mocks.submit).not.toHaveBeenCalled()
  })
})
