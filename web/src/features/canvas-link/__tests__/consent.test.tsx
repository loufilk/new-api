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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { Route as CanvasRoute } from '@/routes/_authenticated/canvas-link'
import { useAuthStore } from '@/stores/auth-store'

import { authorizeCanvasLink } from '../api'
import { parseCanvasLinkSearch, stringifyCanvasLinkSearch } from '../search'

const clients: QueryClient[] = []
const callback = 'https://canvas.example.com/api/auth/callback'

async function renderConsent(
  state = '123456789012345678901234567890',
  extraSearch = ''
) {
  useAuthStore
    .getState()
    .auth.setUser({ id: 7, username: 'qa-member', role: 1 })
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: 0 },
      mutations: { retry: false },
    },
  })
  clients.push(client)
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        enabled: true,
        allowed: true,
        site_url: 'https://canvas.example.com',
        token_name: 'Canvas Studio',
      },
    },
  })
  const root = createRootRoute({ component: Outlet })
  const consent = createRoute({
    getParentRoute: () => root,
    path: '/canvas-link',
    component: CanvasRoute.options.component,
    validateSearch: CanvasRoute.options.validateSearch,
  })
  const dashboard = createRoute({
    getParentRoute: () => root,
    path: '/dashboard',
    component: () => <p>Dashboard</p>,
  })
  const router = createRouter({
    routeTree: root.addChildren([consent, dashboard]),
    parseSearch: parseCanvasLinkSearch,
    stringifySearch: stringifyCanvasLinkSearch,
    history: createMemoryHistory({
      initialEntries: [
        `/canvas-link?redirect_uri=${encodeURIComponent(callback)}&state=${encodeURIComponent(state)}${extraSearch}`,
      ],
    }),
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return { client, user: userEvent.setup() }
}

afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

test('requires one explicit consent, preserves an opaque numeric state and blocks a second pending click', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockImplementation(() => new Promise(() => {}))
  const { user } = await renderConsent()
  const button = await screen.findByRole('button', {
    name: 'Authorize and continue',
  })
  expect(post).not.toHaveBeenCalled()
  expect(screen.getByText('qa-member')).toBeVisible()
  await user.dblClick(button)
  await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
  expect(post).toHaveBeenCalledWith(
    '/api/user/auth/canvas-link/authorize',
    { redirect_uri: callback, state: '123456789012345678901234567890' },
    expect.any(Object)
  )
  expect(button).toBeDisabled()
})

test('cancel returns to the console without issuing an authorization code', async () => {
  const post = vi.spyOn(api, 'post')
  const { user } = await renderConsent()
  await user.click(await screen.findByRole('button', { name: 'Cancel' }))
  expect(await screen.findByText('Dashboard')).toBeVisible()
  expect(post).not.toHaveBeenCalled()
})

test.each(['&state=second', `&redirect_uri=${encodeURIComponent(callback)}`])(
  'rejects duplicate authorization parameters %s before asking for consent',
  async (extraSearch) => {
    const post = vi.spyOn(api, 'post')
    await renderConsent('opaque', extraSearch)
    expect(await screen.findByText('Start from Canvas Studio')).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Authorize and continue' })
    ).not.toBeInTheDocument()
    expect(post).not.toHaveBeenCalled()
  }
)

test.each([
  'https://untrusted.example/api/auth/callback?state=opaque',
  'https://canvas.example.com/unregistered?state=opaque',
  'https://canvas.example.com/api/auth/callback?state=changed',
  'javascript:alert(1)',
])('rejects an unexpected authorization redirect %s', async (redirectTo) => {
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { redirect_to: redirectTo } },
  })
  await expect(
    authorizeCanvasLink({ redirect_uri: callback, state: 'opaque' })
  ).rejects.toThrow('Invalid server response')
})

test('expired browser sessions show a recovery action without refreshing and replaying authorization', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockRejectedValue({ response: { status: 401, data: {} } })
  const { user } = await renderConsent('opaque')
  await user.click(
    await screen.findByRole('button', { name: 'Authorize and continue' })
  )
  expect(
    await screen.findByText(
      'Your sign-in session has expired. Sign in again to continue.'
    )
  ).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Return to Canvas Studio' })
  ).toHaveAttribute('href', 'https://canvas.example.com')
  expect(post).toHaveBeenCalledTimes(1)
  expect(post.mock.calls[0]?.[2]).toMatchObject({ skipAuthRefresh: true })
})
