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
import axios from 'axios'
import { t } from 'i18next'
import { nanoid } from 'nanoid'
import { toast } from 'sonner'

import { apiResourceUrl } from '@/lib/api-url'

import {
  downloadStudioVideo,
  fetchStudioVideo,
  requestStudioImage,
  submitStudioVideo,
} from '../api'
import { STUDIO_STORAGE_SAVE_FAILED } from '../storage/errors'
import { useStudioAssetStore, type NewStudioAsset } from '../stores/asset-store'
import { useStudioNotificationStore } from '../stores/notification-store'
import { isStudioTaskActive, useStudioTaskStore } from '../stores/task-store'
import type {
  StudioAssetOrigin,
  StudioRecipe,
  StudioTask,
  StudioTaskRemote,
} from '../types'
import { refreshStudioBalance } from './balance'
import {
  getVideoCapability,
  resolveImageSize,
  resolveVideoSize,
} from './capabilities'
import type { StudioModel } from './catalog'
import { getStudioDeviceId } from './device'

/**
 * Request inputs that cannot be persisted (files). They are kept while the
 * task can still run or be retried: until it succeeds or is removed.
 */
type TaskInput = {
  group: string
  files: File[]
  mask?: Blob
}

const MAX_CONCURRENT = 2
const VIDEO_POLL_LIMIT_MS = 30 * 60_000

const inputs = new Map<string, TaskInput>()
/** Videos picked up by `resumeStudioTasks` that this page is following. */
const followed = new Set<string>()
const queue: string[] = []
let running = 0

// A removed task can no longer be retried: let go of its files.
useStudioTaskStore.subscribe((state, previous) => {
  if (state.tasks === previous.tasks || inputs.size === 0) return
  const present = new Set(state.tasks.map((task) => task.id))
  for (const id of inputs.keys()) {
    if (!present.has(id)) inputs.delete(id)
  }
})

/** A device that has not reported for this long no longer runs its tasks. */
export const TASK_STALE_AFTER_MS = 120_000
const HEARTBEAT_INTERVAL_MS = 30_000

export const TASK_INTERRUPTED =
  'The page was reloaded before this task finished. Check your usage records before submitting again.'

function findTask(id: string): StudioTask | undefined {
  return useStudioTaskStore.getState().tasks.find((task) => task.id === id)
}

function describeError(error: unknown): string {
  if (axios.isAxiosError(error)) {
    const data = error.response?.data as
      | { error?: { message?: unknown }; message?: unknown }
      | undefined
    const message = data?.error?.message ?? data?.message
    if (typeof message === 'string' && message) return message
  }
  if (error instanceof Error && error.message) return error.message
  return 'Generation failed'
}

function wait(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

async function imageBlob(url: string): Promise<Blob | null> {
  try {
    const response = await fetch(apiResourceUrl(url))
    if (!response.ok) return null
    const blob = await response.blob()
    return blob.type.startsWith('image/') ? blob : null
  } catch {
    // Cross-origin result hosts may refuse the read; the link is kept instead.
    return null
  }
}

function assetName(recipe: StudioRecipe, index: number): string {
  const base = recipe.prompt.trim().slice(0, 24) || recipe.model
  return index > 0 ? `${base} ${index + 1}` : base
}

/**
 * Keep a generated result. When its bytes cannot be stored (cloud storage is
 * full or unreachable) the user is told, and the result is kept as a link if
 * the provider gave one; without a link the task fails with that reason.
 */
async function addResultAsset(
  input: NewStudioAsset,
  fallbackUrl: string | undefined
): Promise<string> {
  const store = useStudioAssetStore.getState()
  try {
    return (await store.addAsset(input)).id
  } catch (error) {
    toast.error(
      t(error instanceof Error ? error.message : STUDIO_STORAGE_SAVE_FAILED)
    )
    if (!input.blob || !fallbackUrl) throw error
    const linked = await store.addAsset({
      ...input,
      blob: undefined,
      url: fallbackUrl,
    })
    return linked.id
  }
}

async function runImage(
  task: StudioTask,
  input: TaskInput
): Promise<Partial<StudioTask>> {
  if (task.recipe.kind !== 'image') return {}
  const recipe = task.recipe
  const sizing = resolveImageSize(recipe.model, recipe.ratio, recipe.resolution)
  const result = await requestStudioImage({
    group: input.group,
    model: recipe.model,
    prompt: recipe.prompt,
    count: recipe.count,
    size: sizing.size,
    resolution: sizing.resolution,
    images: input.files,
    mask: input.mask,
    transparent: recipe.mode === 'remove-background',
    scale: recipe.mode === 'upscale' ? recipe.scale : undefined,
    mode: recipe.mode,
  })
  if (result.images.length === 0) {
    throw new Error(
      'No usable images were returned. Check request status and billing before submitting again.'
    )
  }
  const assetIds = await Promise.all(
    result.images.map(async (image, index) => {
      const blob = await imageBlob(image.url)
      return addResultAsset(
        {
          kind: 'work',
          mediaType: 'image',
          id: `${task.id}-${index}`,
          name: assetName(recipe, index),
          blob: blob ?? undefined,
          url: blob ? undefined : image.url,
          width: image.width,
          height: image.height,
          recipe,
          origin: { ...task.origin, taskId: task.id },
        },
        image.url
      )
    })
  )
  return { assetIds, billingReview: result.billingReview }
}

async function followVideo(
  task: StudioTask,
  remote: StudioTaskRemote
): Promise<Partial<StudioTask>> {
  const deadline = Date.now() + VIDEO_POLL_LIMIT_MS
  let delay = 3000
  while (Date.now() < deadline) {
    let status
    try {
      status = await fetchStudioVideo(remote.group, remote.id)
    } catch (error) {
      const code = axios.isAxiosError(error) ? error.response?.status : 0
      // Client errors are final; network and server errors are retried.
      if (code && code < 500 && code !== 408 && code !== 429) throw error
      await wait(delay)
      delay = Math.min(delay * 2, 15_000)
      continue
    }
    if (status.status === 'failed') {
      throw new Error(status.error || 'Video generation failed')
    }
    if (status.status === 'completed') {
      const blob = await downloadStudioVideo(remote.group, remote.id).catch(
        () => null
      )
      if (!blob && !status.url) throw new Error('Video generation failed')
      const assetId = await addResultAsset(
        {
          kind: 'work',
          mediaType: 'video',
          id: `${task.id}-0`,
          name: assetName(task.recipe, 0),
          blob: blob ?? undefined,
          url: blob ? undefined : status.url,
          recipe: task.recipe,
          origin: { ...task.origin, taskId: task.id },
        },
        status.url
      )
      return { assetIds: [assetId], progress: 100 }
    }
    if (status.progress !== findTask(task.id)?.progress) {
      useStudioTaskStore
        .getState()
        .updateTask(task.id, { progress: status.progress })
    }
    delay = 3000
    await wait(delay)
  }
  throw new Error('The video task timed out. Check your usage records.')
}

async function runVideo(
  task: StudioTask,
  input: TaskInput
): Promise<Partial<StudioTask>> {
  if (task.recipe.kind !== 'video') return {}
  const recipe = task.recipe
  const submitted = await submitStudioVideo({
    group: input.group,
    model: recipe.model,
    prompt: recipe.prompt,
    size: resolveVideoSize(
      getVideoCapability(recipe.model),
      recipe.ratio,
      recipe.resolution
    ),
    duration: recipe.duration,
    images: input.files,
    audio: recipe.audio || undefined,
  })
  const remote: StudioTaskRemote = {
    kind: 'video',
    id: submitted.id,
    group: input.group,
  }
  // Persist the handle first so a reload can pick the task up again.
  useStudioTaskStore.getState().updateTask(task.id, { remote })
  return followVideo(task, remote)
}

async function settle(
  task: StudioTask,
  work: Promise<Partial<StudioTask>>
): Promise<void> {
  const store = useStudioTaskStore.getState()
  let succeeded = false
  try {
    const change = await work
    store.updateTask(task.id, {
      ...change,
      status: 'succeeded',
      finishedAt: Date.now(),
    })
    succeeded = true
    // A finished task is never sent again; a failed one keeps its inputs
    // for a retry.
    inputs.delete(task.id)
  } catch (error) {
    store.updateTask(task.id, {
      status: 'failed',
      error: describeError(error),
      finishedAt: Date.now(),
    })
  }
  followed.delete(task.id)
  let title: string
  if (task.recipe.kind === 'image') {
    title = succeeded ? 'Image task finished' : 'Image task failed'
  } else {
    title = succeeded ? 'Video task finished' : 'Video task failed'
  }
  useStudioNotificationStore.getState().push({
    kind: 'task',
    id: `task-${task.id}`,
    title,
    taskId: task.id,
  })
  void refreshStudioBalance()
}

function pump(): void {
  while (running < MAX_CONCURRENT && queue.length > 0) {
    const id = queue.shift()
    const task = id ? findTask(id) : undefined
    const input = id ? inputs.get(id) : undefined
    if (!task || !input || task.status !== 'queued') continue
    running += 1
    useStudioTaskStore
      .getState()
      .updateTask(task.id, { status: 'running', startedAt: Date.now() })
    const work =
      task.recipe.kind === 'image'
        ? runImage(task, input)
        : runVideo(task, input)
    void settle(task, work).finally(() => {
      running -= 1
      pump()
    })
  }
}

function enqueue(
  fields: Pick<StudioTask, 'recipe' | 'origin' | 'estimatedCost' | 'retryOf'>,
  input: TaskInput
): StudioTask {
  const task: StudioTask = {
    ...fields,
    id: nanoid(),
    status: 'queued',
    assetIds: [],
    createdAt: Date.now(),
    deviceId: getStudioDeviceId(),
    heartbeatAt: Date.now(),
  }
  inputs.set(task.id, input)
  useStudioTaskStore.getState().addTask(task)
  queue.push(task.id)
  keepTasksAlive()
  pump()
  return task
}

export function submitStudioTask(params: {
  recipe: StudioRecipe
  origin: StudioAssetOrigin
  model: StudioModel
  files?: File[]
  mask?: Blob
  estimatedCost?: string | null
}): StudioTask {
  return enqueue(
    {
      recipe: params.recipe,
      origin: params.origin,
      estimatedCost: params.estimatedCost ?? undefined,
    },
    {
      group: params.model.group,
      files: params.files ?? [],
      mask: params.mask,
    }
  )
}

/** Only tasks still waiting in the local queue can be withdrawn. */
export function cancelStudioTask(id: string): void {
  const task = findTask(id)
  if (task?.status !== 'queued') return
  const index = queue.indexOf(id)
  if (index >= 0) queue.splice(index, 1)
  useStudioTaskStore
    .getState()
    .updateTask(id, { status: 'canceled', finishedAt: Date.now() })
}

/** Whether the original inputs are still in memory, so a retry is exact. */
export function canRetryStudioTask(task: StudioTask): boolean {
  return (
    (task.status === 'failed' || task.status === 'canceled') &&
    inputs.has(task.id)
  )
}

export function retryStudioTask(id: string): StudioTask | null {
  const task = findTask(id)
  const input = inputs.get(id)
  if (!task || !input || !canRetryStudioTask(task)) return null
  return enqueue(
    {
      recipe: task.recipe,
      origin: task.origin,
      estimatedCost: task.estimatedCost,
      retryOf: task.id,
    },
    input
  )
}

let heartbeat: ReturnType<typeof setInterval> | null = null

/**
 * While this device runs tasks it stamps them regularly, so other devices of
 * the account can tell a running task from one whose browser was closed.
 */
function keepTasksAlive(): void {
  if (heartbeat !== null) return
  heartbeat = setInterval(() => {
    const store = useStudioTaskStore.getState()
    const deviceId = getStudioDeviceId()
    const active = store.tasks.filter(
      (task) => task.deviceId === deviceId && isStudioTaskActive(task)
    )
    if (active.length === 0 && heartbeat !== null) {
      clearInterval(heartbeat)
      heartbeat = null
      return
    }
    store.updateTasks(
      active.map((task) => task.id),
      { heartbeatAt: Date.now() }
    )
  }, HEARTBEAT_INTERVAL_MS)
}

/**
 * Decide what to do with unfinished tasks this page is not driving.
 *
 * A task of this device was cut off by a reload; a task of another device is
 * left alone while that device still reports, and treated the same way once
 * it has gone silent. Either way a video the gateway is still producing is
 * followed to its end, and everything else is closed, because its request
 * died with the page that sent it.
 */
export function resumeStudioTasks(): void {
  const store = useStudioTaskStore.getState()
  const deviceId = getStudioDeviceId()
  for (const task of store.tasks) {
    if (!isStudioTaskActive(task)) continue
    if (inputs.has(task.id) || followed.has(task.id)) continue
    const foreign = task.deviceId !== undefined && task.deviceId !== deviceId
    const lastSeen = task.heartbeatAt ?? task.createdAt
    if (foreign && Date.now() - lastSeen <= TASK_STALE_AFTER_MS) continue
    if (task.status === 'running' && task.remote) {
      // A second resume must not follow the same task twice.
      followed.add(task.id)
      store.updateTask(task.id, { deviceId, heartbeatAt: Date.now() })
      keepTasksAlive()
      void settle(task, followVideo(task, task.remote))
      continue
    }
    store.updateTask(task.id, {
      status: task.status === 'queued' ? 'canceled' : 'failed',
      error: task.status === 'queued' ? undefined : TASK_INTERRUPTED,
      finishedAt: Date.now(),
    })
  }
}
