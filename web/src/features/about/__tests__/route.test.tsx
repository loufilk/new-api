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
  type AnyRoute,
} from '@tanstack/react-router'
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { Route as AboutRoute } from '@/routes/about'
import { useAuthStore } from '@/stores/auth-store'

const clients: QueryClient[] = []
// Reuse the production behavior without inferring its global route tree in this fixture.
const aboutOptions: Pick<AnyRoute['options'], 'beforeLoad' | 'component'> = {
  beforeLoad: AboutRoute.options.beforeLoad,
  component: AboutRoute.options.component,
}

async function renderAbout(entry: string, content: string) {
  useAuthStore.getState().auth.reset()
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  })
  clients.push(client)
  client.setQueryData(STATUS_QUERY_KEY, {})
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: { success: true, data: url === '/api/about' ? content : '' },
  }))

  const root = createRootRoute({ component: Outlet })
  const about = createRoute({
    getParentRoute: () => root,
    path: '/about',
    ...aboutOptions,
  })
  const router = createRouter({
    routeTree: root.addChildren([about]),
    history: createMemoryHistory({ initialEntries: [entry] }),
  })
  await router.load()
  expect(router.state.matches.at(-1)?.status).toBe('success')
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}

afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

test.each(['/about', '/about/'])(
  'opening %s with empty content renders its explanation without a document redirect',
  async (entry) => {
    await renderAbout(entry, '')
    expect(
      await screen.findByRole('heading', { name: 'No About Content Set' })
    ).toBeVisible()
  }
)

test('opening About with configured content displays that content', async () => {
  await renderAbout(
    '/about',
    '# About this service\n\nA configured introduction.'
  )
  expect(
    await screen.findByRole('heading', { name: 'About this service' })
  ).toBeVisible()
  expect(screen.getByText('A configured introduction.')).toBeVisible()
})
