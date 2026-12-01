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
import { beforeEach, describe, expect, test, vi } from 'vitest'

import {
  downloadStudioVideo,
  fetchStudioVideo,
  requestStudioImage,
  submitStudioVideo,
} from '../../api'
import { resetStudioMemoryStorage } from '../../storage/studio-db'
import { useStudioAssetStore } from '../../stores/asset-store'
import { useStudioNotificationStore } from '../../stores/notification-store'
import { useStudioTaskStore } from '../../stores/task-store'
import type { StudioRecipe, StudioTask } from '../../types'
import type { StudioModel } from '../catalog'
import {
  cancelStudioTask,
  canRetryStudioTask,
  resumeStudioTasks,
  retryStudioTask,
  submitStudioTask,
  TASK_INTERRUPTED,
} from '../task-runner'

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

const imageRecipe: StudioRecipe = {
  kind: 'image',
  mode: 'generate',
  prompt: 'a quiet lake',
  model: 'gpt-image-1',
  ratio: '1:1',
  resolution: '1k',
  count: 1,
}

const videoRecipe: StudioRecipe = {
  kind: 'video',
  mode: 'text',
  prompt: 'waves',
  model: 'sora-2',
  ratio: '16:9',
  resolution: '720p',
  duration: 4,
  audio: false,
}

function task(id: string): StudioTask | undefined {
  return useStudioTaskStore.getState().tasks.find((item) => item.id === id)
}

function generated(url: string) {
  return {
    id: url,
    url,
    source: 'url' as const,
    prompt: 'a quiet lake',
    model: 'gpt-image-1',
    createdAt: 1,
  }
}

beforeEach(async () => {
  resetStudioMemoryStorage()
  useStudioAssetStore.setState({ ownerId: null, hydrated: false, assets: [] })
  useStudioTaskStore.setState({ ownerId: null, hydrated: false, tasks: [] })
  useStudioNotificationStore.setState({ ownerId: null, notifications: [] })
  await useStudioAssetStore.getState().hydrate(1)
  await useStudioTaskStore.getState().hydrate(1)
  await useStudioNotificationStore.getState().hydrate(1)
  // Result hosts are not reachable in tests: the link is kept as the source.
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => {
      throw new Error('offline')
    })
  )
})

describe('studio task runner', () => {
  test('a finished image task saves its results to assets and notifies', async () => {
    vi.mocked(requestStudioImage).mockResolvedValue({
      images: [generated('https://cdn.example/a.png')],
      billingReview: false,
    })

    const submitted = submitStudioTask({
      recipe: imageRecipe,
      origin: { page: 'image' },
      model: imageModel,
      estimatedCost: '$0.04',
    })

    await vi.waitFor(() => expect(task(submitted.id)?.status).toBe('succeeded'))
    const assets = useStudioAssetStore.getState().assets
    expect(assets).toHaveLength(1)
    expect(assets[0]).toMatchObject({
      kind: 'work',
      mediaType: 'image',
      recipe: imageRecipe,
      origin: { page: 'image', taskId: submitted.id },
      source: { type: 'url', url: 'https://cdn.example/a.png' },
    })
    expect(task(submitted.id)?.assetIds).toEqual([assets[0].id])
    expect(
      useStudioNotificationStore.getState().notifications[0]
    ).toMatchObject({
      kind: 'task',
      title: 'Image task finished',
      taskId: submitted.id,
    })
    expect(vi.mocked(requestStudioImage).mock.calls[0][0]).toMatchObject({
      group: 'default',
      model: 'gpt-image-1',
      size: '1024x1024',
      count: 1,
    })
  })

  test('a failed task keeps the server reason and can be retried with the same input', async () => {
    vi.mocked(requestStudioImage)
      .mockRejectedValueOnce(new Error('upstream refused the prompt'))
      .mockResolvedValueOnce({
        images: [generated('https://cdn.example/b.png')],
        billingReview: false,
      })

    const first = submitStudioTask({
      recipe: imageRecipe,
      origin: { page: 'image' },
      model: imageModel,
    })
    await vi.waitFor(() => expect(task(first.id)?.status).toBe('failed'))
    expect(task(first.id)?.error).toBe('upstream refused the prompt')
    expect(useStudioAssetStore.getState().assets).toEqual([])

    const failed = task(first.id)
    expect(failed && canRetryStudioTask(failed)).toBe(true)
    const second = retryStudioTask(first.id)
    await vi.waitFor(() =>
      expect(task(second?.id ?? '')?.status).toBe('succeeded')
    )
    expect(task(first.id)?.status).toBe('failed')
    expect(task(second?.id ?? '')?.retryOf).toBe(first.id)
  })

  test('an empty result is a failure, not a silent success', async () => {
    vi.mocked(requestStudioImage).mockResolvedValue({
      images: [],
      billingReview: false,
    })
    const submitted = submitStudioTask({
      recipe: imageRecipe,
      origin: { page: 'image' },
      model: imageModel,
    })
    await vi.waitFor(() => expect(task(submitted.id)?.status).toBe('failed'))
    expect(task(submitted.id)?.error).toContain('No usable images')
  })

  test('only two tasks run at once and a queued task can be withdrawn', async () => {
    const release: (() => void)[] = []
    vi.mocked(requestStudioImage).mockImplementation(
      () =>
        new Promise((resolve) => {
          release.push(() =>
            resolve({
              images: [generated('https://cdn.example/c.png')],
              billingReview: false,
            })
          )
        })
    )
    const submit = () =>
      submitStudioTask({
        recipe: imageRecipe,
        origin: { page: 'image' },
        model: imageModel,
      })
    const [a, b, c] = [submit(), submit(), submit()]

    await vi.waitFor(() => expect(release).toHaveLength(2))
    expect(task(a.id)?.status).toBe('running')
    expect(task(b.id)?.status).toBe('running')
    expect(task(c.id)?.status).toBe('queued')

    cancelStudioTask(c.id)
    cancelStudioTask(a.id)
    expect(task(c.id)?.status).toBe('canceled')
    expect(task(a.id)?.status).toBe('running')

    for (const done of release) done()
    await vi.waitFor(() => expect(task(b.id)?.status).toBe('succeeded'))
    expect(vi.mocked(requestStudioImage)).toHaveBeenCalledTimes(2)
  })

  test('a video task stores the downloaded video once the gateway reports completion', async () => {
    vi.mocked(submitStudioVideo).mockResolvedValue({
      id: 'task_1',
      status: 'queued',
      progress: 0,
    })
    vi.mocked(fetchStudioVideo).mockResolvedValue({
      id: 'task_1',
      status: 'completed',
      progress: 100,
    })
    vi.mocked(downloadStudioVideo).mockResolvedValue(
      new Blob(['mp4'], { type: 'video/mp4' })
    )

    const submitted = submitStudioTask({
      recipe: videoRecipe,
      origin: { page: 'video' },
      model: { ...imageModel, name: 'sora-2', kind: 'video' },
    })

    await vi.waitFor(() => expect(task(submitted.id)?.status).toBe('succeeded'))
    expect(task(submitted.id)?.remote).toEqual({
      kind: 'video',
      id: 'task_1',
      group: 'default',
    })
    expect(useStudioAssetStore.getState().assets[0]).toMatchObject({
      mediaType: 'video',
      source: { type: 'blob', mime: 'video/mp4' },
    })
    expect(vi.mocked(submitStudioVideo).mock.calls[0][0]).toMatchObject({
      size: '1280x720',
      duration: 4,
    })
  })

  test('after a reload a submitted video is followed again and a lost image request is closed', async () => {
    vi.mocked(fetchStudioVideo).mockResolvedValue({
      id: 'task_9',
      status: 'failed',
      progress: 0,
      error: 'content policy',
    })
    const base = {
      origin: { page: 'video' as const },
      assetIds: [],
      createdAt: 1,
    }
    useStudioTaskStore.getState().addTask({
      ...base,
      id: 'video-running',
      recipe: videoRecipe,
      status: 'running',
      remote: { kind: 'video', id: 'task_9', group: 'default' },
    })
    useStudioTaskStore.getState().addTask({
      ...base,
      id: 'image-running',
      recipe: imageRecipe,
      status: 'running',
    })
    useStudioTaskStore.getState().addTask({
      ...base,
      id: 'image-queued',
      recipe: imageRecipe,
      status: 'queued',
    })

    resumeStudioTasks()

    expect(task('image-running')).toMatchObject({
      status: 'failed',
      error: TASK_INTERRUPTED,
    })
    expect(task('image-queued')?.status).toBe('canceled')
    await vi.waitFor(() =>
      expect(task('video-running')).toMatchObject({
        status: 'failed',
        error: 'content policy',
      })
    )
    expect(vi.mocked(submitStudioVideo)).not.toHaveBeenCalled()
  })
})
