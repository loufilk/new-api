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
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { Route as RedemptionCodesRoute } from '@/routes/_authenticated/redemption-codes/index'
import { useAuthStore } from '@/stores/auth-store'

import { Redemptions } from '..'

const page = { items: [], total: 0, page: 1, page_size: 10 }
let client: QueryClient

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
})

afterEach(() => {
  cleanup()
  client.clear()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

async function open(role: number, address = '/redemption-codes') {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'operator', role })
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValue({ data: { success: true, data: page } })
  const root = createRootRoute()
  const authenticated = createRoute({
    getParentRoute: () => root,
    id: '_authenticated',
  })
  const codes = createRoute({
    getParentRoute: () => authenticated,
    path: 'redemption-codes/',
    validateSearch: RedemptionCodesRoute.options.validateSearch,
    component: Redemptions,
  })
  const router = createRouter({
    routeTree: root.addChildren([authenticated.addChildren([codes])]),
    history: createMemoryHistory({ initialEntries: [address] }),
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>
  )
  return { get, router, user: userEvent.setup() }
}

it('root reads platform codes first and opens agent sales in their own tab', async () => {
  const { router, user } = await open(ROLE.SUPER_ADMIN)
  const platform = await screen.findByRole('tab', {
    name: 'Platform redemption codes',
  })
  expect(platform).toHaveAttribute('aria-selected', 'true')
  expect(screen.queryByRole('spinbutton', { name: 'Agent ID' })).toBeNull()

  await user.click(screen.getByRole('tab', { name: 'Issued by agents' }))
  expect(
    await screen.findByRole('spinbutton', { name: 'Agent ID' })
  ).toBeVisible()
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({ source: 'agents' })
  )
})

it('a link to one agent opens that agent’s sales', async () => {
  await open(ROLE.SUPER_ADMIN, '/redemption-codes?agent_user_id=42')
  expect(
    await screen.findByRole('spinbutton', { name: 'Agent ID' })
  ).toHaveValue(42)
})

it('ordinary administrators see platform codes without agent sales', async () => {
  await open(ROLE.ADMIN)
  expect(
    await screen.findByRole('heading', { name: 'Redemption Codes' })
  ).toBeVisible()
  expect(screen.queryByRole('tab', { name: 'Issued by agents' })).toBeNull()
})
