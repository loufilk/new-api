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
import { describe, expect, test } from 'vitest'

import {
  buildEditsFormData,
  buildGenerationsBody,
  isAbortError,
  normalizeImageResponse,
} from '../lib/request-builders'

describe('buildGenerationsBody constructs the JSON generations request', () => {
  test.each([
    'grok-imagine-image',
    'grok-imagine-image-quality',
    'grok-imagine-image-2.0',
  ])(
    '%s sends a native aspect ratio and omits stale pixel sizes and unsupported options',
    (model) => {
      const body = buildGenerationsBody({
        model,
        prompt: 'A lake',
        count: 2,
        size: '1024x1024',
        quality: 'high',
        style: 'vivid',
      })
      expect(body).toMatchObject({
        aspect_ratio: 'auto',
        resolution: '1k',
        n: 2,
      })
      expect(body).not.toHaveProperty('size')
      expect(body).not.toHaveProperty('style')
      if (model === 'grok-imagine-image-2.0') {
        expect(body.quality).toBe('low')
      } else {
        expect(body).not.toHaveProperty('quality')
      }
    }
  )
  test('includes model/prompt/n/response_format plus supported options', () => {
    const body = buildGenerationsBody({
      model: 'dall-e-3',
      prompt: 'a lake at sunrise',
      count: 4,
      size: '1792x1024',
      quality: 'hd',
      style: 'vivid',
    })
    expect(body).toEqual({
      model: 'dall-e-3',
      prompt: 'a lake at sunrise',
      n: 1,
      response_format: 'url',
      size: '1792x1024',
      quality: 'hd',
      style: 'vivid',
    })
  })

  test('omits quality/style/response_format when the model family does not support them', () => {
    const body = buildGenerationsBody({
      model: 'grok-beta',
      prompt: 'a city',
      count: 2,
      size: '',
      quality: '',
      style: '',
    })
    expect(body).toEqual({
      model: 'grok-beta',
      prompt: 'a city',
      n: 2,
    })
  })

  test('normalizes NaN counts to 1 instead of sending NaN upstream', () => {
    const body = buildGenerationsBody({
      model: 'gpt-image-2',
      prompt: 'a city',
      count: Number.NaN,
      size: 'auto',
      quality: 'medium',
      style: '',
    })
    expect(body.n).toBe(1)
  })

  test('normalizes infinite counts to 1 before clamping', () => {
    const capped = buildGenerationsBody({
      model: 'gpt-image-2',
      prompt: 'a city',
      count: Number.POSITIVE_INFINITY,
      size: 'auto',
      quality: 'medium',
      style: '',
    })
    expect(capped.n).toBe(1)
    const single = buildGenerationsBody({
      model: 'dall-e-3',
      prompt: 'a city',
      count: Number.POSITIVE_INFINITY,
      size: '1024x1024',
      quality: 'hd',
      style: 'vivid',
    })
    expect(single.n).toBe(1)
  })
})

describe('buildEditsFormData constructs the multipart edits request', () => {
  test.each([
    ['photo.PNG', 'image/png'],
    ['photo.jpeg', 'image/jpeg'],
    ['photo.webp', 'image/webp'],
  ])('preserves the image MIME type for an untyped %s upload', (name, mime) => {
    const form = buildEditsFormData({
      model: 'gpt-image-2',
      prompt: 'Edit this',
      count: 1,
      size: 'auto',
      images: [new File(['image bytes'], name)],
    })
    const upload = form.get('image') as File
    expect(upload.name).toBe(name)
    expect(upload.type).toBe(mime)
    expect(upload.size).toBe(11)
  })

  test('sends a single file as image and clamps count and references', () => {
    const first = new File(['a'], 'a.png', { type: 'image/png' })
    const second = new File(['b'], 'b.png', { type: 'image/png' })
    const form = buildEditsFormData({
      model: 'dall-e-2',
      prompt: 'edit this',
      count: 4,
      size: '1024x1024',
      images: [first, second],
    })
    expect(form.get('model')).toBe('dall-e-2')
    expect(form.get('prompt')).toBe('edit this')
    expect(form.get('n')).toBe('4')
    expect(form.get('size')).toBe('1024x1024')
    expect(form.get('response_format')).toBe('url')
    expect((form.get('image') as File).name).toBe('a.png')
  })

  test('sends multiple files as image[] for models with four references', () => {
    const files = [0, 1, 2].map(
      (index) =>
        new File([String(index)], `${index}.png`, { type: 'image/png' })
    )
    const form = buildEditsFormData({
      model: 'gpt-image-2',
      prompt: 'blend these',
      count: 2,
      size: 'auto',
      images: files,
    })
    expect(form.getAll('image[]')).toHaveLength(3)
    expect(form.get('n')).toBe('2')
  })

  test('normalizes NaN and infinite counts to 1', () => {
    const nanForm = buildEditsFormData({
      model: 'dall-e-2',
      prompt: 'edit this',
      count: Number.NaN,
      size: '1024x1024',
      images: [new File(['a'], 'a.png', { type: 'image/png' })],
    })
    expect(nanForm.get('n')).toBe('1')
    const infiniteForm = buildEditsFormData({
      model: 'dall-e-2',
      prompt: 'edit this',
      count: Number.POSITIVE_INFINITY,
      size: '1024x1024',
      images: [new File(['a'], 'a.png', { type: 'image/png' })],
    })
    expect(infiniteForm.get('n')).toBe('1')
  })
})

describe('normalizeImageResponse handles url and b64_json payloads', () => {
  test.each([
    [
      { url: 'https://cdn.example/single.png' },
      'https://cdn.example/single.png',
      'url',
    ],
    [
      { b64_json: 'aGVsbG8=', mime_type: 'image/webp' },
      'data:image/webp;base64,aGVsbG8=',
      'b64',
    ],
  ])(
    'normalizes a single object-shaped image result: %j',
    (item, url, source) => {
      const images = normalizeImageResponse({
        data: { data: item },
        prompt: 'A lake',
        model: 'gpt-image-2',
        size: '1024x1024',
      })

      expect(images).toEqual([expect.objectContaining({ url, source })])
    }
  )

  test.each([{}, { url: 'javascript:alert(1)' }, { b64_json: 42 }])(
    'ignores an object result without a safe image payload: %j',
    (item) => {
      expect(
        normalizeImageResponse({
          data: { data: item },
          prompt: 'A lake',
          model: 'gpt-image-2',
          size: 'auto',
        })
      ).toEqual([])
    }
  )

  test('malformed items do not discard valid images in a mixed response', () => {
    expect(
      normalizeImageResponse({
        data: {
          data: [
            null,
            7,
            { b64_json: 42 },
            { url: 'https://cdn.example/valid.png' },
          ],
        },
        prompt: 'A lake',
        model: 'gpt-image-2',
        size: 'auto',
      })
    ).toEqual([
      expect.objectContaining({ url: 'https://cdn.example/valid.png' }),
    ])
  })

  test('keeps remote urls and converts base64 into data urls', () => {
    const images = normalizeImageResponse({
      data: {
        data: [
          { url: 'https://cdn.example/a.png' },
          { url: 'https://cdn.example/b.png' },
          { b64_json: 'aGVsbG8=' },
          {},
        ],
      },
      prompt: 'a lake',
      model: 'dall-e-3',
      size: '1024x1024',
    })
    // The base64 row pairs with the first URL row as the same picture.
    expect(images.map(({ url, source }) => ({ url, source }))).toEqual([
      { url: 'data:image/png;base64,aGVsbG8=', source: 'b64' },
      { url: 'https://cdn.example/b.png', source: 'url' },
    ])
  })

  test('returns empty for malformed payloads', () => {
    expect(
      normalizeImageResponse({ data: null, prompt: 'p', model: 'm', size: '' })
    ).toEqual([])
  })

  test('does not claim requested WxH values are actual image dimensions', () => {
    const images = normalizeImageResponse({
      data: {
        data: [{ b64_json: 'aGVsbG8=' }, { b64_json: 'd29ybGQ=' }],
      },
      prompt: 'a lake',
      model: 'gpt-image-2',
      size: '1792x1024',
    })
    expect(images).toHaveLength(2)
    expect(images[0].width).toBeUndefined()
    expect(images[0].height).toBeUndefined()
    expect(images[1].width).toBeUndefined()
    expect(images[1].height).toBeUndefined()
  })

  test('leaves width/height undefined for auto or empty sizes', () => {
    for (const size of ['auto', '']) {
      const images = normalizeImageResponse({
        data: { data: [{ url: 'https://cdn.example/a.png' }] },
        prompt: 'a lake',
        model: 'gpt-image-2',
        size,
      })
      expect(images).toHaveLength(1)
      expect(images[0].width).toBeUndefined()
      expect(images[0].height).toBeUndefined()
    }
  })
})

describe('isAbortError detects cancellation', () => {
  test('recognizes DOM abort and axios canceled errors', () => {
    expect(isAbortError(new DOMException('aborted', 'AbortError'))).toBe(true)
    expect(isAbortError({ code: 'ERR_CANCELED' })).toBe(true)
    expect(isAbortError(new Error('boom'))).toBe(false)
  })
})

test('official Grok forwards selected native 2K resolution without splitting a batch', () => {
  expect(
    buildGenerationsBody({
      model: 'grok-imagine-image',
      prompt: 'A lake',
      count: 4,
      size: '16:9',
      quality: '',
      style: '',
      resolution: '2k',
    })
  ).toMatchObject({
    model: 'grok-imagine-image',
    n: 4,
    aspect_ratio: '16:9',
    resolution: '2k',
  })
})

test('custom Grok aliases cannot silently downgrade a requested 2K resolution', () => {
  expect(() =>
    buildGenerationsBody({
      model: 'grok-imagine-image-2.0-console',
      prompt: 'A lake',
      count: 2,
      size: '16:9',
      quality: 'low',
      style: '',
      resolution: '2k',
    })
  ).toThrow('Unsupported image resolution for this model')
})

test.each([
  ['gpt-image-2', '2048x2048'],
  ['gpt-image-2', '3840x2160'],
  ['gpt-image-2-2k', '2560x1440'],
  ['gpt-image-2-4k', '2880x2880'],
])(
  'GPT size and quality stay identical in generation and edit requests (%s, %s)',
  (model, size) => {
    const params = {
      model,
      size,
      quality: 'high',
      prompt: 'A lake',
      count: 3,
      style: '',
    }
    expect(buildGenerationsBody(params)).toEqual({
      model,
      size,
      quality: 'high',
      prompt: 'A lake',
      n: 3,
    })
    const form = buildEditsFormData({
      ...params,
      images: [new File(['x'], 'reference.png', { type: 'image/png' })],
    })
    expect(form.get('size')).toBe(size)
    expect(form.get('quality')).toBe('high')
    expect(form.get('n')).toBe('3')
    expect(form.has('response_format')).toBe(false)
    expect(form.has('resolution')).toBe(false)
  }
)
