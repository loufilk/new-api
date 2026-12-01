import { beforeEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import {
  downloadStudioVideo,
  fetchStudioVideo,
  requestPromptAssist,
  requestStudioImage,
  submitStudioVideo,
} from '../api'

vi.mock('@/lib/api', () => ({ api: { get: vi.fn(), post: vi.fn() } }))

const post = vi.mocked(api.post)
const get = vi.mocked(api.get)

function lastPost() {
  const [url, body, config] = post.mock.calls.at(-1) ?? []
  return {
    url,
    body,
    headers: (config?.headers ?? {}) as Record<string, string>,
  }
}

beforeEach(() => {
  post.mockReset()
  get.mockReset()
})

describe('studio requests use the account session, never an API key', () => {
  test('text-to-image goes to the session image route with the chosen group', async () => {
    post.mockResolvedValue({
      data: { data: [{ url: 'https://cdn.example/a.png' }] },
      headers: {},
    })

    const result = await requestStudioImage({
      group: 'default',
      model: 'gpt-image-2',
      prompt: 'a kite',
      count: 1,
      size: '1024x1024',
      images: [],
    })

    const request = lastPost()
    expect(request.url).toBe('/pg/images/generations')
    expect(request.headers).toEqual({ 'X-Relay-Group': 'default' })
    expect(request.headers).not.toHaveProperty('Authorization')
    expect(request.body).toMatchObject({ model: 'gpt-image-2', n: 1 })
    expect(result.images[0].url).toBe('https://cdn.example/a.png')
  })

  test('an edit sends the image and its mask to the session edit route', async () => {
    post.mockResolvedValue({ data: { data: [] }, headers: {} })
    const image = new File(['png'], 'source.png', { type: 'image/png' })
    const mask = new Blob(['mask'], { type: 'image/png' })

    await requestStudioImage({
      group: 'art',
      model: 'gpt-image-2',
      prompt: 'replace the sky',
      count: 1,
      size: 'auto',
      images: [image],
      mask,
    })

    const request = lastPost()
    expect(request.url).toBe('/pg/images/edits')
    expect(request.headers).toEqual({ 'X-Relay-Group': 'art' })
    const form = request.body as FormData
    expect(form.get('image')).toBeInstanceOf(File)
    expect(form.get('mask')).toBeInstanceOf(File)
    expect(form.get('prompt')).toBe('replace the sky')
  })

  test('a video is submitted, followed and downloaded through session routes', async () => {
    post.mockResolvedValue({ data: { id: 'task_1', status: 'queued' } })
    const submitted = await submitStudioVideo({
      group: 'video',
      model: 'wan-video',
      prompt: 'waves',
      size: '1280x720',
      duration: 5,
      images: [],
    })
    expect(lastPost()).toMatchObject({
      url: '/pg/videos',
      headers: { 'X-Relay-Group': 'video' },
      body: { model: 'wan-video', size: '1280x720', duration: 5 },
    })
    expect(submitted).toMatchObject({ id: 'task_1', status: 'queued' })

    get.mockResolvedValueOnce({
      data: {
        id: 'task_1',
        status: 'failed',
        progress: 40,
        error: { message: 'content policy' },
      },
    })
    expect(await fetchStudioVideo('video', 'task_1')).toEqual({
      id: 'task_1',
      status: 'failed',
      progress: 40,
      error: 'content policy',
      url: undefined,
    })
    expect(get.mock.calls[0][0]).toBe('/pg/videos/task_1')

    get.mockResolvedValueOnce({
      data: new Blob(['mp4'], { type: 'video/mp4' }),
    })
    expect((await downloadStudioVideo('video', 'task_1')).type).toBe(
      'video/mp4'
    )
    expect(get.mock.calls[1][0]).toBe('/pg/videos/task_1/content')
  })

  test('a status answered as a gateway task record is read like the video object', async () => {
    get.mockResolvedValueOnce({
      data: {
        code: 'success',
        data: {
          task_id: 'task_1',
          status: 'SUCCESS',
          progress: '100%',
          fail_reason: '',
          data: { metadata: { url: 'https://cdn.example/v.mp4' } },
        },
      },
    })
    expect(await fetchStudioVideo('video', 'task_1')).toEqual({
      id: 'task_1',
      status: 'completed',
      progress: 100,
      error: undefined,
      url: 'https://cdn.example/v.mp4',
    })

    get.mockResolvedValueOnce({
      data: {
        code: 'success',
        data: {
          task_id: 'task_1',
          status: 'FAILURE',
          progress: '0%',
          fail_reason: 'content policy',
        },
      },
    })
    expect(await fetchStudioVideo('video', 'task_1')).toMatchObject({
      status: 'failed',
      error: 'content policy',
    })
  })

  test('a fixed-size model is submitted without a size', async () => {
    post.mockResolvedValue({ data: { id: 'task_2', status: 'queued' } })
    await submitStudioVideo({
      group: 'video',
      model: 'minimax-h3',
      prompt: 'waves',
      size: '',
      duration: 4,
      images: [],
    })
    expect(lastPost().body).not.toHaveProperty('size')
  })

  test('a response without a task id is an error, not a silent success', async () => {
    post.mockResolvedValue({ data: { status: 'queued' } })
    await expect(
      submitStudioVideo({
        group: 'video',
        model: 'wan-video',
        prompt: 'waves',
        size: '1280x720',
        duration: 5,
        images: [],
      })
    ).rejects.toThrow('Video generation failed')
  })

  test('the prompt assistant uses the session chat route and its group', async () => {
    post.mockResolvedValue({
      data: { choices: [{ message: { content: '  a detailed prompt  ' } }] },
    })

    const prompt = await requestPromptAssist({
      group: 'default',
      model: 'gpt-mini',
      kind: 'image',
      prompt: 'cat',
    })

    expect(prompt).toBe('a detailed prompt')
    expect(lastPost()).toMatchObject({
      url: '/pg/chat/completions',
      body: { model: 'gpt-mini', group: 'default', stream: false },
    })
  })
})
