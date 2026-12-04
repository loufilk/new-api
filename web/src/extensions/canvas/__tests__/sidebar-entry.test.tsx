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
import { act, renderHook, waitFor } from '@testing-library/react'
import type { AxiosAdapter } from 'axios'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import type { SidebarData } from '@/components/layout/types'

const configUrl = '/api/user/auth/canvas-link/config'
const siteUrl = 'https://canvas.example.com/'

type ConfigReply = { status: number; data: unknown }

function hasCanvasEntry(sidebar: SidebarData): boolean {
  return sidebar.navGroups.some((group) =>
    group.items.some((item) => 'url' in item && item.url === siteUrl)
  )
}

async function setup(options: {
  signedIn: boolean
  config: ConfigReply | ConfigReply[]
}) {
  const configRequests: string[] = []
  const configReplies = Array.isArray(options.config)
    ? [...options.config]
    : null
  const { api } = await import('@/lib/api')
  const adapter: AxiosAdapter = async (config) => {
    let reply: ConfigReply = { status: 200, data: { success: true, data: {} } }
    if (config.url === configUrl) {
      reply = configReplies
        ? (configReplies.shift() ?? reply)
        : (options.config as ConfigReply)
    }
    if (config.url === configUrl) configRequests.push(config.url)
    const response = {
      data: reply.data,
      status: reply.status,
      statusText: String(reply.status),
      headers: {},
      config,
    }
    if (reply.status >= 400) {
      const { AxiosError } = await import('axios')
      throw new AxiosError('failed', undefined, config, undefined, response)
    }
    return response
  }
  api.defaults.adapter = adapter

  const { useAuthStore } = await import('@/stores/auth-store')
  useAuthStore.getState().auth.reset('idle')
  if (options.signedIn) {
    useAuthStore
      .getState()
      .auth.setUser({ id: 7, username: 'member', role: 1, group: 'default' })
  }

  const { setSidebarNavigationExtensions } =
    await import('@/extensions/sidebar-navigation')
  const { canvasSidebarNavigationExtension } = await import('../index')
  setSidebarNavigationExtensions([canvasSidebarNavigationExtension])

  const { createAppQueryClient } = await import('@/lib/query-client')
  const { useSidebarData } = await import('@/hooks/use-sidebar-data')
  const client = createAppQueryClient()
  const mount = () =>
    renderHook(() => useSidebarData(), {
      wrapper: (props: { children: ReactNode }) => (
        <QueryClientProvider client={client}>
          {props.children}
        </QueryClientProvider>
      ),
    })
  return { view: mount(), mount, client, configRequests, useAuthStore }
}

function configReply(enabled: boolean, allowed: boolean): ConfigReply {
  return {
    status: 200,
    data: {
      success: true,
      data: { enabled, allowed, site_url: siteUrl },
    },
  }
}

beforeEach(() => {
  vi.resetModules()
  localStorage.clear()
})

afterEach(() => {
  localStorage.clear()
})

describe('canvas sidebar entry', () => {
  test('a 404 stays idle on remount', async () => {
    const key = ['canvas-link', 'config']
    const { view, mount, client, configRequests } = await setup({
      signedIn: true,
      config: { status: 404, data: { success: false } },
    })
    await waitFor(() => expect(client.getQueryState(key)?.status).toBe('error'))
    view.unmount()
    const next = mount()
    expect(client.getQueryState(key)?.fetchStatus).toBe('idle')
    expect(hasCanvasEntry(next.result.current)).toBe(false)
    expect(configRequests).toHaveLength(1)
  })

  test('a 503 is retried on remount', async () => {
    const { view, mount, client, configRequests } = await setup({
      signedIn: true,
      config: [
        { status: 503, data: { success: false } },
        configReply(true, true),
      ],
    })
    await waitFor(() =>
      expect(client.getQueryState(['canvas-link', 'config'])?.status).toBe(
        'error'
      )
    )
    view.unmount()
    const next = mount()
    await waitFor(() => expect(hasCanvasEntry(next.result.current)).toBe(true))
    expect(configRequests).toHaveLength(2)
  })
  test('an enabled and allowed config adds a canvas site link to the chat group before third-party presets', async () => {
    const { view } = await setup({
      signedIn: true,
      config: configReply(true, true),
    })

    await waitFor(() => expect(hasCanvasEntry(view.result.current)).toBe(true))
    const chat = view.result.current.navGroups.find(
      (group) => group.id === 'chat'
    )
    const canvasIndex =
      chat?.items.findIndex((item) => 'url' in item && item.url === siteUrl) ??
      -1
    const presetsIndex =
      chat?.items.findIndex((item) => item.type === 'chat-presets') ?? -1
    expect(canvasIndex).toBeGreaterThanOrEqual(0)
    expect(canvasIndex).toBe(presetsIndex - 1)
    expect(chat?.items[canvasIndex]?.external).toBe(true)
  })

  test('a site address that is not http(s) gets no entry', async () => {
    const { view, configRequests } = await setup({
      signedIn: true,
      config: {
        status: 200,
        data: {
          success: true,
          data: {
            enabled: true,
            allowed: true,
            site_url: 'javascript:alert(1)',
          },
        },
      },
    })

    await waitFor(() => expect(configRequests).toHaveLength(1))
    await act(async () => {})
    expect(
      view.result.current.navGroups
        .find((group) => group.id === 'chat')
        ?.items.some((item) => 'external' in item && item.external)
    ).toBe(false)
  })

  test('a member outside the allowed groups gets no entry', async () => {
    const { view, configRequests } = await setup({
      signedIn: true,
      config: configReply(true, false),
    })

    await waitFor(() => expect(configRequests).toHaveLength(1))
    await act(async () => {})
    expect(hasCanvasEntry(view.result.current)).toBe(false)
  })

  test('a disabled module (404) gets no entry', async () => {
    const { view, configRequests } = await setup({
      signedIn: true,
      config: {
        status: 404,
        data: { success: false, code: 'CANVAS_LINK_DISABLED', message: 'off' },
      },
    })

    await waitFor(() => expect(configRequests).toHaveLength(1))
    await act(async () => {})
    expect(hasCanvasEntry(view.result.current)).toBe(false)
  })

  test('a transient config failure is retried when the connection returns', async () => {
    const { view, configRequests } = await setup({
      signedIn: true,
      config: [
        { status: 503, data: { success: false, message: 'busy' } },
        configReply(true, true),
      ],
    })
    await waitFor(() => expect(configRequests).toHaveLength(1))
    await act(async () => {})
    expect(hasCanvasEntry(view.result.current)).toBe(false)

    act(() => {
      window.dispatchEvent(new Event('offline'))
      window.dispatchEvent(new Event('online'))
    })

    await waitFor(() => expect(hasCanvasEntry(view.result.current)).toBe(true))
    expect(configRequests).toHaveLength(2)
  })

  test('a disabled module is not asked again on reconnect', async () => {
    const { configRequests } = await setup({
      signedIn: true,
      config: {
        status: 404,
        data: { success: false, code: 'CANVAS_LINK_DISABLED', message: 'off' },
      },
    })
    await waitFor(() => expect(configRequests).toHaveLength(1))
    await act(async () => {})

    act(() => {
      window.dispatchEvent(new Event('offline'))
      window.dispatchEvent(new Event('online'))
    })
    await act(async () => {})

    expect(configRequests).toHaveLength(1)
  })

  test('a signed-out visitor gets no entry and no config request', async () => {
    const { view, configRequests } = await setup({
      signedIn: false,
      config: configReply(true, true),
    })

    await act(async () => {})
    expect(configRequests).toHaveLength(0)
    expect(hasCanvasEntry(view.result.current)).toBe(false)
  })

  test('signing out removes a visible entry', async () => {
    const { view, useAuthStore } = await setup({
      signedIn: true,
      config: configReply(true, true),
    })
    await waitFor(() => expect(hasCanvasEntry(view.result.current)).toBe(true))

    act(() => useAuthStore.getState().auth.reset('complete'))

    expect(hasCanvasEntry(view.result.current)).toBe(false)
  })
})
