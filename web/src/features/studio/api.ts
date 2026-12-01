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
import { t } from 'i18next'

import { getModelCapability } from '@/features/image-generation/lib/model-capabilities'
import { readReferenceImageDataUrl } from '@/features/image-generation/lib/reference-data-url'
import {
  buildEditsFormData,
  buildGenerationsBody,
  normalizeImageResponse,
} from '@/features/image-generation/lib/request-builders'
import type { GeneratedImage } from '@/features/image-generation/types'
import { api } from '@/lib/api'

/**
 * Session relay: requests go out with the dashboard session and are billed
 * to the account wallet. `group` picks the account group used for routing.
 */
const sessionRequest = (group: string, signal?: AbortSignal) => ({
  headers: { 'X-Relay-Group': group },
  signal,
  skipErrorHandler: true,
})

export type StudioImageRequest = {
  group: string
  model: string
  prompt: string
  count: number
  size: string
  resolution?: string
  images: File[]
  /** PNG whose transparent pixels mark the area to repaint. */
  mask?: Blob
  /** Ask for a transparent background (background removal). */
  transparent?: boolean
  /** Enlargement factor for upscaler models. */
  scale?: number
  signal?: AbortSignal
}

export type StudioImageResult = {
  images: GeneratedImage[]
  billingReview: boolean
}

export async function requestStudioImage(
  params: StudioImageRequest
): Promise<StudioImageResult> {
  const capability = getModelCapability(params.model)
  const base = { ...params, quality: '', style: '' }
  const hasImages = params.images.length > 0
  let body: FormData | Record<string, unknown>
  if (!hasImages) {
    body = buildGenerationsBody(base)
  } else if (capability.requestFormat === 'grok') {
    const urls = await Promise.all(
      params.images.map((file) =>
        readReferenceImageDataUrl(file, params.signal)
      )
    )
    body = {
      ...buildGenerationsBody(base),
      images: urls.map((url) => ({ url })),
    }
  } else if (capability.maxReferenceImages === 0) {
    // Upscalers are not in the reference-image table, whose builder would
    // drop the source image; send the minimal edit form instead.
    const form = new FormData()
    form.append('model', params.model)
    form.append('prompt', params.prompt)
    form.append('image', params.images[0], params.images[0].name)
    form.append('n', '1')
    if (params.scale) form.append('scale', String(params.scale))
    body = form
  } else {
    const form = buildEditsFormData(base)
    if (params.mask) form.append('mask', params.mask, 'mask.png')
    if (params.transparent) form.append('background', 'transparent')
    body = form
  }
  const res = await api.post(
    `/pg/images/${hasImages ? 'edits' : 'generations'}`,
    body,
    sessionRequest(params.group, params.signal)
  )
  const header =
    typeof res.headers?.get === 'function'
      ? res.headers.get('X-New-Api-Billing-State')
      : res.headers?.['x-new-api-billing-state']
  return {
    images: normalizeImageResponse({
      data: res.data,
      prompt: params.prompt,
      model: params.model,
      size: params.size,
    }),
    billingReview: header === 'review',
  }
}

export type StudioVideoStatus = {
  id: string
  status: 'queued' | 'in_progress' | 'completed' | 'failed' | 'unknown'
  progress: number
  error?: string
  /** Direct result link, when the upstream publishes one. */
  url?: string
}

const TASK_STATUS: Record<string, StudioVideoStatus['status']> = {
  NOT_START: 'queued',
  SUBMITTED: 'queued',
  QUEUED: 'queued',
  IN_PROGRESS: 'in_progress',
  SUCCESS: 'completed',
  FAILURE: 'failed',
}

/**
 * The gateway answers a status query in one of two shapes, depending on the
 * channel that owns the task: the OpenAI video object, or its own task record
 * (`{ code, data: { status: 'SUCCESS', progress: '100%', data: <video> } }`).
 */
function parseVideo(data: unknown): StudioVideoStatus {
  const envelope = (data ?? {}) as {
    data?: {
      task_id?: unknown
      status?: unknown
      progress?: unknown
      fail_reason?: unknown
      data?: { metadata?: { url?: unknown } | null } | null
    } | null
  }
  const record = envelope.data
  if (record && typeof record.task_id === 'string' && record.task_id) {
    const url = record.data?.metadata?.url
    return {
      id: record.task_id,
      status: TASK_STATUS[String(record.status)] ?? 'unknown',
      progress: Number.parseInt(String(record.progress ?? '0'), 10) || 0,
      error:
        typeof record.fail_reason === 'string' && record.fail_reason
          ? record.fail_reason
          : undefined,
      url: typeof url === 'string' ? url : undefined,
    }
  }
  const video = (data ?? {}) as {
    id?: unknown
    task_id?: unknown
    status?: unknown
    progress?: unknown
    error?: { message?: unknown } | null
    metadata?: { url?: unknown } | null
  }
  const id = typeof video.id === 'string' ? video.id : video.task_id
  if (typeof id !== 'string' || !id) {
    throw new Error(t('Video generation failed'))
  }
  const known = ['queued', 'in_progress', 'completed', 'failed']
  return {
    id,
    status: known.includes(video.status as string)
      ? (video.status as StudioVideoStatus['status'])
      : 'unknown',
    progress: typeof video.progress === 'number' ? video.progress : 0,
    error:
      typeof video.error?.message === 'string'
        ? video.error.message
        : undefined,
    url:
      typeof video.metadata?.url === 'string' ? video.metadata.url : undefined,
  }
}

export async function submitStudioVideo(params: {
  group: string
  model: string
  prompt: string
  size: string
  duration: number
  /** Reference images in order; for first/last frame the order is first, last. */
  images: File[]
  audio?: boolean
  signal?: AbortSignal
}): Promise<StudioVideoStatus> {
  const images = await Promise.all(
    params.images.map((file) => readReferenceImageDataUrl(file, params.signal))
  )
  const body: Record<string, unknown> = {
    model: params.model,
    prompt: params.prompt,
    duration: params.duration,
    seconds: String(params.duration),
  }
  // Models with a single fixed resolution reject any size.
  if (params.size) body.size = params.size
  if (images.length > 0) body.images = images
  if (params.audio !== undefined) body.metadata = { audio: params.audio }
  const res = await api.post(
    '/pg/videos',
    body,
    sessionRequest(params.group, params.signal)
  )
  return parseVideo(res.data)
}

export async function fetchStudioVideo(
  group: string,
  id: string,
  signal?: AbortSignal
): Promise<StudioVideoStatus> {
  const res = await api.get(`/pg/videos/${encodeURIComponent(id)}`, {
    ...sessionRequest(group, signal),
    timeout: 15_000,
    disableDuplicate: true,
  })
  return parseVideo(res.data)
}

/** The finished video's bytes, proxied by the gateway. */
export async function downloadStudioVideo(
  group: string,
  id: string,
  signal?: AbortSignal
): Promise<Blob> {
  const res = await api.get(`/pg/videos/${encodeURIComponent(id)}/content`, {
    ...sessionRequest(group, signal),
    responseType: 'blob',
    disableDuplicate: true,
  })
  const blob = res.data as Blob
  if (!(blob instanceof Blob) || !blob.type.startsWith('video/')) {
    throw new Error(t('Video generation failed'))
  }
  return blob
}

/** "帮写提示词": ask a chat model to expand a short idea into a full prompt. */
export async function requestPromptAssist(params: {
  group: string
  model: string
  kind: 'image' | 'video'
  prompt: string
  signal?: AbortSignal
}): Promise<string> {
  const instruction =
    params.kind === 'image'
      ? 'Rewrite the user idea as one detailed image generation prompt covering subject, setting, composition, lighting and style.'
      : 'Rewrite the user idea as one detailed video generation prompt covering scene, subject, action and camera movement.'
  const res = await api.post(
    '/pg/chat/completions',
    {
      model: params.model,
      group: params.group,
      stream: false,
      messages: [
        {
          role: 'system',
          content: `${instruction} Answer in the language of the user idea. Return the prompt only, without quotes or explanations.`,
        },
        { role: 'user', content: params.prompt },
      ],
    },
    sessionRequest(params.group, params.signal)
  )
  const content = res.data?.choices?.[0]?.message?.content
  if (typeof content !== 'string' || !content.trim()) {
    throw new Error(t('Prompt assistant returned nothing'))
  }
  return content.trim()
}
