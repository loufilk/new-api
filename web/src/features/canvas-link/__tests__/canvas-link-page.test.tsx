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
import { QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import axios, {
  type AxiosAdapter,
  type InternalAxiosRequestConfig,
} from 'axios'
import i18next from 'i18next'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import { api } from '@/lib/api'
import { createAppQueryClient } from '@/lib/query-client'

import { CanvasLink } from '../index'

const callback = 'https://canvas.example.com/api/auth/callback'
const linkState = 'Q2FudmFzU3RhdGVfMDEyMzQ1Njc4OQ'
const originalAdapter = api.defaults.adapter
const replace = vi.fn()

type Reply = { status: number; data: unknown; headers?: Record<string, string> }
let requests: InternalAxiosRequestConfig[] = []

function respondWith(replies: Record<string, Reply[]>) {
  const adapter: AxiosAdapter = async (config) => {
    requests.push(config)
    const reply = replies[config.url ?? '']?.shift()
    if (!reply) throw new Error(`unexpected request ${config.url}`)
    const response = {
      data: reply.data,
      status: reply.status,
      statusText: String(reply.status),
      headers: reply.headers ?? {},
      config,
    }
    if (reply.status >= 400) {
      throw new axios.AxiosError(
        'Request failed',
        undefined,
        config,
        undefined,
        response
      )
    }
    return response
  }
  api.defaults.adapter = adapter
}

function renderPage(redirectUri: string | null, state: string | null) {
  return render(
    <QueryClientProvider client={createAppQueryClient()}>
      <CanvasLink redirectUri={redirectUri} state={state} />
    </QueryClientProvider>
  )
}

const authorizeUrl = '/api/user/auth/canvas-link/authorize'

beforeEach(() => {
  i18next.addResourceBundle('en', 'translation', en.translation)
  requests = []
  replace.mockReset()
  const realWindow = window
  vi.stubGlobal(
    'window',
    new Proxy(realWindow, {
      get(target, property) {
        if (property === 'location') return { ...target.location, replace }
        return Reflect.get(target, property, target)
      },
    })
  )
})

afterEach(() => {
  vi.useRealTimers()
  api.defaults.adapter = originalAdapter
  vi.unstubAllGlobals()
})

describe('canvas link page with redirect_uri and state', () => {
  test('authorizes once and replaces the page with the returned callback', async () => {
    const redirectTo = `${callback}?code=one-time&state=${linkState}`
    respondWith({
      [authorizeUrl]: [
        {
          status: 200,
          data: { success: true, data: { redirect_to: redirectTo } },
        },
      ],
    })

    renderPage(callback, linkState)

    await waitFor(() => expect(replace).toHaveBeenCalledWith(redirectTo))
    expect(requests).toHaveLength(1)
    expect(requests[0].method).toBe('post')
    expect(JSON.parse(requests[0].data as string)).toEqual({
      redirect_uri: callback,
      state: linkState,
    })
    expect(screen.getByText('Entering Wanchuan Canvas...')).toBeInTheDocument()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  test('a member outside the allowed groups sees the not-available explanation without retry', async () => {
    respondWith({
      [authorizeUrl]: [
        {
          status: 403,
          data: {
            success: false,
            code: 'CANVAS_LINK_NOT_ALLOWED',
            message: 'no',
          },
        },
      ],
    })

    renderPage(callback, linkState)

    expect(
      await screen.findByText(
        'Wanchuan Canvas is not available for your account'
      )
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Retry' })
    ).not.toBeInTheDocument()
    expect(replace).not.toHaveBeenCalled()
  })

  test('a rejected callback or state shows the invalid link explanation', async () => {
    respondWith({
      [authorizeUrl]: [
        {
          status: 400,
          data: {
            success: false,
            code: 'CANVAS_LINK_INVALID_REQUEST',
            message: 'bad',
          },
        },
      ],
    })

    renderPage(callback, linkState)

    expect(
      await screen.findByText('Invalid Wanchuan Canvas link')
    ).toBeInTheDocument()
    expect(replace).not.toHaveBeenCalled()
  })

  test('a disabled module shows the not-enabled explanation', async () => {
    respondWith({
      [authorizeUrl]: [
        {
          status: 404,
          data: {
            success: false,
            code: 'CANVAS_LINK_DISABLED',
            message: 'off',
          },
        },
      ],
    })

    renderPage(callback, linkState)

    expect(
      await screen.findByText('Wanchuan Canvas is not enabled')
    ).toBeInTheDocument()
  })

  test.each([undefined, 'oops', '0'])(
    'a rate limit without a positive delay (%s) offers retry',
    async (header) => {
      respondWith({
        [authorizeUrl]: [
          {
            status: 429,
            data: { success: false, message: 'slow down' },
            headers: header ? { 'retry-after': header } : {},
          },
        ],
      })

      renderPage(callback, linkState)

      expect(
        await screen.findByText('Too many Wanchuan Canvas sign-in attempts')
      ).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
    }
  )

  test.each([
    [540, 'Retry will be available in 9:00.', true],
    [
      541,
      'Wait 9:01, then restart sign-in from the Wanchuan Canvas site.',
      false,
    ],
  ] as const)(
    'Retry-After of %i seconds respects time already spent on the page',
    async (seconds, message, canRetry) => {
      vi.useFakeTimers()
      await vi.advanceTimersByTimeAsync(29_999)
      respondWith({
        [authorizeUrl]: [
          {
            status: 429,
            headers: { 'retry-after': String(seconds) },
            data: { success: false },
          },
        ],
      })
      renderPage(callback, linkState)
      await act(() => vi.advanceTimersByTimeAsync(1))
      expect(screen.getByText(message)).toBeInTheDocument()
      await act(() => vi.advanceTimersByTimeAsync(seconds * 1000 - 2))
      expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull()
      await act(() => vi.advanceTimersByTimeAsync(2))
      expect(Boolean(screen.queryByRole('button', { name: 'Retry' }))).toBe(
        canRetry
      )
      expect(requests).toHaveLength(1)
    }
  )

  test('an HTTP-date counts down and a second 429 starts a fresh wait', async () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-01-01T00:00:00Z'))
    respondWith({
      [authorizeUrl]: [
        {
          status: 429,
          headers: { 'retry-after': 'Thu, 01 Jan 2026 00:01:01 GMT' },
          data: {},
        },
        { status: 429, headers: { 'retry-after': '1200' }, data: {} },
      ],
    })
    renderPage(callback, linkState)
    await act(() => vi.advanceTimersByTimeAsync(1))
    expect(
      screen.getByText('Retry will be available in 1:01.')
    ).toBeInTheDocument()
    await act(() => vi.advanceTimersByTimeAsync(2000))
    expect(
      screen.getByText('Retry will be available in 0:59.')
    ).toBeInTheDocument()
    await act(() => vi.advanceTimersByTimeAsync(59_000))
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await act(() => vi.advanceTimersByTimeAsync(1))
    expect(
      screen.getByText(
        'Wait 20:00, then restart sign-in from the Wanchuan Canvas site.'
      )
    ).toBeInTheDocument()
    await act(() => vi.advanceTimersByTimeAsync(1000))
    expect(
      screen.getByText(
        'Wait 19:59, then restart sign-in from the Wanchuan Canvas site.'
      )
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull()
    expect(requests).toHaveLength(2)
  })

  test('an unexpected failure offers retry, and retry authorizes again', async () => {
    const redirectTo = `${callback}?code=second&state=${linkState}`
    respondWith({
      [authorizeUrl]: [
        { status: 500, data: { success: false, message: 'boom' } },
        {
          status: 200,
          data: { success: true, data: { redirect_to: redirectTo } },
        },
      ],
    })

    renderPage(callback, linkState)
    await userEvent.click(await screen.findByRole('button', { name: 'Retry' }))

    await waitFor(() => expect(replace).toHaveBeenCalledWith(redirectTo))
    expect(requests).toHaveLength(2)
  })

  test('a returned target that is not http(s) is never opened', async () => {
    respondWith({
      [authorizeUrl]: [
        {
          status: 200,
          data: { success: true, data: { redirect_to: 'javascript:alert(1)' } },
        },
      ],
    })

    renderPage(callback, linkState)

    expect(
      await screen.findByText('Could not open Wanchuan Canvas')
    ).toBeInTheDocument()
    expect(replace).not.toHaveBeenCalled()
  })

  test('only one of the two parameters is an invalid link and sends no request', async () => {
    respondWith({})

    renderPage(null, linkState)

    expect(
      await screen.findByText('Invalid Wanchuan Canvas link')
    ).toBeInTheDocument()
    expect(requests).toHaveLength(0)
  })
})

describe('canvas link page without parameters', () => {
  test('a visit without redirect_uri and state is an invalid link and sends no request', async () => {
    respondWith({})

    renderPage(null, null)

    expect(
      await screen.findByText('Invalid Wanchuan Canvas link')
    ).toBeInTheDocument()
    expect(requests).toHaveLength(0)
    expect(replace).not.toHaveBeenCalled()
  })
})
