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
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, waitFor } from '@testing-library/react'
import axios from 'axios'
import i18next from 'i18next'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import en from '@/i18n/locales/en.json'

const callback = 'https://canvas.example.com/api/auth/callback'
const originalAdapter = axios.defaults.adapter

beforeEach(() => {
  i18next.addResourceBundle('en', 'translation', en.translation)
  vi.resetModules()
  localStorage.clear()
  sessionStorage.clear()
})

afterEach(() => {
  axios.defaults.adapter = originalAdapter
  vi.unstubAllGlobals()
})

test('an anonymous visit goes to sign-in and keeps the full canvas query for the return trip', async () => {
  axios.defaults.adapter = async (config) => ({
    data: { success: false },
    status: 401,
    statusText: 'Unauthorized',
    headers: {},
    config,
  })
  const { useAuthStore } = await import('@/stores/auth-store')
  useAuthStore.getState().auth.reset('idle')
  const { Route } = await import('@/routes/_authenticated/route')
  const beforeLoad = Route.options.beforeLoad as unknown as (args: {
    location: { href: string }
  }) => Promise<unknown>
  const root = createRootRoute()
  const protectedRoute = createRoute({
    getParentRoute: () => root,
    id: 'authenticated',
    beforeLoad: (args) => beforeLoad(args),
  })
  const canvasLink = createRoute({
    getParentRoute: () => protectedRoute,
    path: '/canvas-link',
  })
  const signIn = createRoute({ getParentRoute: () => root, path: '/sign-in' })
  const entry = `/canvas-link?redirect_uri=${encodeURIComponent(callback)}&state=Q2FudmFzU3RhdGVfMDEyMzQ1Njc4OQ`
  const router = createRouter({
    routeTree: root.addChildren([
      protectedRoute.addChildren([canvasLink]),
      signIn,
    ]),
    history: createMemoryHistory({ initialEntries: [entry] }),
  })

  await router.load()

  expect(router.state.location.pathname).toBe('/sign-in')
  expect(router.state.location.search).toEqual({ redirect: entry })
})

async function renderCanvasLinkRoute(search: string) {
  const bodies: unknown[] = []
  const { api } = await import('@/lib/api')
  api.defaults.adapter = async (config) => {
    bodies.push(JSON.parse(config.data as string))
    return {
      data: { success: false, code: 'CANVAS_LINK_NOT_ALLOWED' },
      status: 403,
      statusText: 'Forbidden',
      headers: {},
      config,
    }
  }
  const { createAppQueryClient } = await import('@/lib/query-client')
  const { Route } = await import('@/routes/_authenticated/canvas-link')
  const root = createRootRoute()
  const canvasLink = createRoute({
    getParentRoute: () => root,
    path: '/canvas-link',
    validateSearch: Route.options.validateSearch,
    component: Route.options.component,
  })
  const router = createRouter({
    routeTree: root.addChildren([canvasLink]),
    history: createMemoryHistory({ initialEntries: [`/canvas-link${search}`] }),
  })
  const view = render(
    <QueryClientProvider client={createAppQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return { bodies, view }
}

test('the route passes redirect_uri and state from the query to authorize', async () => {
  const state = 'Q2FudmFzU3RhdGVfMDEyMzQ1Njc4OQ'
  const { bodies } = await renderCanvasLinkRoute(
    `?redirect_uri=${encodeURIComponent(callback)}&state=${state}`
  )

  await waitFor(() => expect(bodies).toHaveLength(1))
  expect(bodies[0]).toEqual({ redirect_uri: callback, state })
})

test('a state the router decodes as a number is reported as an invalid link, never sent altered', async () => {
  const { bodies, view } = await renderCanvasLinkRoute(
    `?redirect_uri=${encodeURIComponent(callback)}&state=12345678901234567890123`
  )

  expect(
    await view.findByText('Invalid Wanchuan Canvas link')
  ).toBeInTheDocument()
  expect(bodies).toHaveLength(0)
})
