import { beforeEach, describe, expect, test, vi } from 'vitest'

import {
  downloadStudioVideo,
  fetchStudioVideo,
  requestStudioImage,
} from '../../api'
import {
  resetStudioMemoryStorage,
  putStudioRecord,
} from '../../storage/studio-db'
import { useStudioAssetStore } from '../../stores/asset-store'
import { useStudioNotificationStore } from '../../stores/notification-store'
import { useStudioTaskStore } from '../../stores/task-store'
import type { StudioRecipe, StudioTask } from '../../types'
import type { StudioModel } from '../catalog'
import { getStudioDeviceId } from '../device'
import {
  resumeStudioTasks,
  submitStudioTask,
  TASK_INTERRUPTED,
  TASK_STALE_AFTER_MS,
} from '../task-runner'
import { syncStudioTasks } from '../task-sync'

vi.mock('../../api', () => ({
  requestStudioImage: vi.fn(),
  submitStudioVideo: vi.fn(),
  fetchStudioVideo: vi.fn(),
  downloadStudioVideo: vi.fn(),
}))
vi.mock('../balance', () => ({ refreshStudioBalance: vi.fn(async () => {}) }))

const NOW = 1_800_000_000_000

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

const model: StudioModel = {
  name: 'gpt-image-1',
  kind: 'image',
  group: 'default',
  description: '',
  vendor: '',
  requestPriceUSD: null,
}

function foreignTask(id: string, change: Partial<StudioTask> = {}): StudioTask {
  return {
    id,
    recipe: imageRecipe,
    status: 'running',
    origin: { page: 'image' },
    assetIds: [],
    createdAt: NOW - 60_000,
    deviceId: 'another-device',
    heartbeatAt: NOW - 5_000,
    ...change,
  }
}

function task(id: string): StudioTask | undefined {
  return useStudioTaskStore.getState().tasks.find((item) => item.id === id)
}

beforeEach(async () => {
  localStorage.clear()
  resetStudioMemoryStorage()
  vi.spyOn(Date, 'now').mockReturnValue(NOW)
  useStudioAssetStore.setState({ ownerId: null, hydrated: false, assets: [] })
  useStudioTaskStore.setState({ ownerId: null, hydrated: false, tasks: [] })
  useStudioNotificationStore.setState({ ownerId: null, notifications: [] })
  await useStudioAssetStore.getState().hydrate(1)
  await useStudioTaskStore.getState().hydrate(1)
  await useStudioNotificationStore.getState().hydrate(1)
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => {
      throw new Error('offline')
    })
  )
})

describe('studio tasks shared between devices', () => {
  test('a submitted task records the device that runs it', () => {
    vi.mocked(requestStudioImage).mockReturnValue(new Promise(() => {}))

    const submitted = submitStudioTask({
      recipe: imageRecipe,
      origin: { page: 'image' },
      model,
    })

    expect(task(submitted.id)).toMatchObject({
      deviceId: getStudioDeviceId(),
      heartbeatAt: NOW,
    })
  })

  test("another device's live task is shown and left alone", () => {
    useStudioTaskStore.getState().addTask(foreignTask('remote-live'))
    useStudioTaskStore.getState().addTask(
      foreignTask('remote-video', {
        recipe: videoRecipe,
        remote: { kind: 'video', id: 'task_7', group: 'video' },
      })
    )

    resumeStudioTasks()

    expect(task('remote-live')?.status).toBe('running')
    expect(task('remote-video')?.status).toBe('running')
    expect(fetchStudioVideo).not.toHaveBeenCalled()
  })

  test('a task whose device went silent is closed, and its video is taken over', async () => {
    const silent = NOW - TASK_STALE_AFTER_MS - 1
    useStudioTaskStore
      .getState()
      .addTask(foreignTask('lost-image', { heartbeatAt: silent }))
    useStudioTaskStore.getState().addTask(
      foreignTask('lost-video', {
        recipe: videoRecipe,
        heartbeatAt: silent,
        remote: { kind: 'video', id: 'task_7', group: 'video' },
      })
    )
    vi.mocked(fetchStudioVideo).mockResolvedValue({
      id: 'task_7',
      status: 'completed',
      progress: 100,
    })
    vi.mocked(downloadStudioVideo).mockResolvedValue(
      new Blob(['mp4'], { type: 'video/mp4' })
    )

    resumeStudioTasks()

    expect(task('lost-image')).toMatchObject({
      status: 'failed',
      error: TASK_INTERRUPTED,
    })
    expect(task('lost-video')?.deviceId).toBe(getStudioDeviceId())
    await vi.waitFor(() => expect(task('lost-video')?.status).toBe('succeeded'))
  })

  test('a result saved twice for the same task is one asset, not two', async () => {
    vi.mocked(fetchStudioVideo).mockResolvedValue({
      id: 'task_7',
      status: 'completed',
      progress: 100,
    })
    vi.mocked(downloadStudioVideo).mockResolvedValue(
      new Blob(['mp4'], { type: 'video/mp4' })
    )
    const record = foreignTask('twice', {
      recipe: videoRecipe,
      heartbeatAt: NOW - TASK_STALE_AFTER_MS - 1,
      remote: { kind: 'video', id: 'task_7', group: 'video' },
    })
    // The first device already stored the result before it went silent.
    await useStudioAssetStore.getState().addAsset({
      id: 'twice-0',
      kind: 'work',
      mediaType: 'video',
      name: 'waves',
      url: 'https://cdn.example/old.mp4',
    })
    useStudioTaskStore.getState().addTask(record)

    resumeStudioTasks()
    await vi.waitFor(() => expect(task('twice')?.status).toBe('succeeded'))

    const assets = useStudioAssetStore.getState().assets
    expect(assets.map((asset) => asset.id)).toEqual(['twice-0'])
    expect(task('twice')?.assetIds).toEqual(['twice-0'])
    expect(
      useStudioNotificationStore
        .getState()
        .notifications.filter((item) => item.taskId === 'twice')
    ).toHaveLength(1)
  })

  test("syncing picks up another device's progress, results and notifications without touching this device's running task", async () => {
    vi.mocked(requestStudioImage).mockReturnValue(new Promise(() => {}))
    const mine = submitStudioTask({
      recipe: imageRecipe,
      origin: { page: 'image' },
      model,
    })
    useStudioTaskStore.getState().addTask(foreignTask('theirs'))

    // The other device finishes and writes its records to shared storage.
    await putStudioRecord(1, 'tasks', 'theirs', {
      ...foreignTask('theirs'),
      status: 'succeeded',
      assetIds: ['theirs-0'],
      finishedAt: NOW,
    })
    await putStudioRecord(1, 'assets', 'theirs-0', {
      id: 'theirs-0',
      kind: 'work',
      mediaType: 'image',
      name: 'from the other device',
      source: { type: 'url', url: 'https://cdn.example/t.png' },
      favorite: false,
      createdAt: NOW,
      updatedAt: NOW,
    })
    await putStudioRecord(1, 'notifications', 'task-theirs', {
      id: 'task-theirs',
      kind: 'task',
      title: 'Image task finished',
      taskId: 'theirs',
      createdAt: NOW,
      read: false,
    })
    // A stale copy of this device's own task must not overwrite live state.
    await putStudioRecord(1, 'tasks', mine.id, { ...mine, status: 'queued' })

    await syncStudioTasks()

    expect(task('theirs')).toMatchObject({
      status: 'succeeded',
      assetIds: ['theirs-0'],
    })
    expect(task(mine.id)?.status).toBe('running')
    expect(
      useStudioAssetStore.getState().assets.map((asset) => asset.id)
    ).toContain('theirs-0')
    expect(
      useStudioNotificationStore.getState().notifications.map((n) => n.id)
    ).toContain('task-theirs')
  })

  test('a task removed on another device disappears here too', async () => {
    useStudioTaskStore
      .getState()
      .addTask(foreignTask('gone', { status: 'failed', finishedAt: NOW }))
    useStudioTaskStore.getState().removeTasks(['gone'])
    useStudioTaskStore.setState({
      tasks: [foreignTask('gone', { status: 'failed', finishedAt: NOW })],
    })

    await syncStudioTasks()

    expect(task('gone')).toBeUndefined()
  })
})
