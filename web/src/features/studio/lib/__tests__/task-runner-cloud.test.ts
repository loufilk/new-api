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
import { toast } from 'sonner'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import {
  downloadStudioVideo,
  fetchStudioVideo,
  requestStudioImage,
  submitStudioVideo,
} from '../../api'
import { installFakeStudioGateway } from '../../storage/__tests__/fake-gateway'
import { STUDIO_STORAGE_FULL } from '../../storage/errors'
import {
  initStudioStorage,
  resetStudioMemoryStorage,
  resetStudioStorage,
} from '../../storage/studio-db'
import { useStudioAssetStore } from '../../stores/asset-store'
import { useStudioNotificationStore } from '../../stores/notification-store'
import { useStudioTaskStore } from '../../stores/task-store'
import type { StudioModel } from '../catalog'
import { submitStudioTask } from '../task-runner'

vi.mock('@/lib/api', () => ({
  api: { get: vi.fn(), put: vi.fn(), delete: vi.fn() },
}))
vi.mock('sonner', () => ({ toast: { info: vi.fn(), error: vi.fn() } }))
vi.mock('../../api', () => ({
  requestStudioImage: vi.fn(),
  submitStudioVideo: vi.fn(),
  fetchStudioVideo: vi.fn(),
  downloadStudioVideo: vi.fn(),
}))
vi.mock('../balance', () => ({ refreshStudioBalance: vi.fn(async () => {}) }))

const imageModel: StudioModel = {
  name: 'gpt-image-1',
  kind: 'image',
  group: 'default',
  description: '',
  vendor: '',
  requestPriceUSD: 0.04,
}
const videoModel: StudioModel = { ...imageModel, name: 'sora-2', kind: 'video' }

let gateway: ReturnType<typeof installFakeStudioGateway>

function task(id: string) {
  return useStudioTaskStore.getState().tasks.find((item) => item.id === id)
}

function submitVideo() {
  vi.mocked(submitStudioVideo).mockResolvedValue({
    id: 'v1',
    status: 'queued',
    progress: 0,
  })
  vi.mocked(downloadStudioVideo).mockResolvedValue(
    new Blob(['mp4'], { type: 'video/mp4' })
  )
  return submitStudioTask({
    recipe: {
      kind: 'video',
      mode: 'text',
      prompt: 'waves',
      model: 'sora-2',
      ratio: '16:9',
      resolution: '720p',
      duration: 4,
      audio: false,
    },
    origin: { page: 'video' },
    model: videoModel,
  })
}

beforeEach(async () => {
  resetStudioStorage()
  resetStudioMemoryStorage()
  gateway = installFakeStudioGateway()
  await initStudioStorage()
  useStudioAssetStore.setState({ ownerId: null, hydrated: false, assets: [] })
  useStudioTaskStore.setState({ ownerId: null, hydrated: false, tasks: [] })
  useStudioNotificationStore.setState({ ownerId: null, notifications: [] })
  await useStudioAssetStore.getState().hydrate(1)
  await useStudioTaskStore.getState().hydrate(1)
  await useStudioNotificationStore.getState().hydrate(1)
  // The result host serves the image, so the runner tries to store its bytes.
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => ({
      ok: true,
      blob: async () => new Blob(['png'], { type: 'image/png' }),
    }))
  )
})

describe('generated results when cloud storage is full', () => {
  test('an image whose upload is refused is kept as a link and the user is told', async () => {
    gateway.full = true
    vi.mocked(requestStudioImage).mockResolvedValue({
      images: [
        {
          id: 'a',
          url: 'https://cdn.example/a.png',
          source: 'url',
          prompt: 'a quiet lake',
          model: 'gpt-image-1',
          createdAt: 1,
        },
      ],
      billingReview: false,
    })

    const submitted = submitStudioTask({
      recipe: {
        kind: 'image',
        mode: 'generate',
        prompt: 'a quiet lake',
        model: 'gpt-image-1',
        ratio: '1:1',
        resolution: '1k',
        count: 1,
      },
      origin: { page: 'image' },
      model: imageModel,
    })

    await vi.waitFor(() => expect(task(submitted.id)?.status).toBe('succeeded'))
    const assets = useStudioAssetStore.getState().assets
    expect(assets).toHaveLength(1)
    expect(assets[0].source).toEqual({
      type: 'url',
      url: 'https://cdn.example/a.png',
    })
    expect(task(submitted.id)?.assetIds).toEqual([assets[0].id])
    expect(toast.error).toHaveBeenCalledWith(STUDIO_STORAGE_FULL)
  })

  test('a video with a link is kept as a link when its upload is refused', async () => {
    gateway.full = true
    vi.mocked(fetchStudioVideo).mockResolvedValue({
      id: 'v1',
      status: 'completed',
      progress: 100,
      url: 'https://cdn.example/v1.mp4',
    })

    const submitted = submitVideo()

    await vi.waitFor(() => expect(task(submitted.id)?.status).toBe('succeeded'))
    expect(useStudioAssetStore.getState().assets[0].source).toEqual({
      type: 'url',
      url: 'https://cdn.example/v1.mp4',
    })
    expect(toast.error).toHaveBeenCalledWith(STUDIO_STORAGE_FULL)
  })

  test('a video without a link fails with the storage reason instead of vanishing', async () => {
    gateway.full = true
    vi.mocked(fetchStudioVideo).mockResolvedValue({
      id: 'v1',
      status: 'completed',
      progress: 100,
    })

    const submitted = submitVideo()

    await vi.waitFor(() => expect(task(submitted.id)?.status).toBe('failed'))
    expect(task(submitted.id)?.error).toBe(STUDIO_STORAGE_FULL)
    expect(toast.error).toHaveBeenCalledWith(STUDIO_STORAGE_FULL)
    expect(useStudioAssetStore.getState().assets).toEqual([])
  })
})
