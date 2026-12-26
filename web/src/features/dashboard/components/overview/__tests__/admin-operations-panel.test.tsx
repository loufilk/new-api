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
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import type { AdminOverview } from '@/features/dashboard/types'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { AdminOperationsPanel } from '../admin-operations-panel'

const quiet: AdminOverview = {
  sampled_at: 2,
  day_start: 1,
  today: { quota: 0, requests: 0, users: 0 },
  yesterday: { quota: 0, requests: 0, users: 0 },
  top_ups: [],
  channels: { enabled: 3, manually_disabled: 1, auto_disabled: 0 },
  arrears: { users: 0, quota: 0 },
  tickets_awaiting_reply: 0,
  errors: 0,
  billing_failed: 0,
}

let client: QueryClient

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.restoreAllMocks()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
})

async function renderPanel(
  overview: Partial<AdminOverview>,
  role: number = ROLE.SUPER_ADMIN
) {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'operator', role })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { ...quiet, ...overview } },
  })
  const router = createRouter({
    routeTree: createRootRoute({ component: AdminOperationsPanel }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  await screen.findByRole('region', { name: 'Site today' })
}

it('links each open item to the page that resolves it', async () => {
  await renderPanel({
    billing_failed: 4,
    tickets_awaiting_reply: 2,
    channels: { enabled: 3, manually_disabled: 0, auto_disabled: 1 },
    arrears: { users: 1, quota: -500000 },
  })
  const targets = screen
    .getAllByRole('listitem')
    .map((item) => item.querySelector('a')?.getAttribute('href'))
  expect(targets).toEqual([
    '/system-settings/billing/speed',
    expect.stringMatching(/^\/channels\?.*disabled/),
    '/support',
    '/users',
  ])
})

it('shows failed charges to an ordinary administrator without a root-only link', async () => {
  await renderPanel({ billing_failed: 4 }, ROLE.ADMIN)
  expect(screen.getByRole('listitem').querySelector('a')).toBeNull()
})

it('does not report an unreadable billing queue as clear', async () => {
  await renderPanel({ billing_failed: null })
  expect(
    screen.getByText('No open items. Billing status could not be read.')
  ).toBeVisible()
  expect(screen.queryByText('Nothing needs attention right now')).toBeNull()
})

it('keeps the figures and offers no comparison when yesterday had no usage', async () => {
  await renderPanel({ today: { quota: 500000, requests: 7, users: 2 } })
  expect(screen.getByText('7')).toBeVisible()
  expect(screen.getAllByText('No data for this time yesterday')).toHaveLength(3)
})

it('shows each top-up currency with its own order count', async () => {
  await renderPanel({
    top_ups: [
      { currency: 'USD', exponent: 2, amount_minor: 1200, orders: 2 },
      { currency: 'CNY', exponent: 2, amount_minor: 998800, orders: 1 },
    ],
  })
  expect(screen.getByText(/USD/)).toHaveTextContent(/12\.00.*2 orders/)
  expect(screen.getByText(/CNY/)).toHaveTextContent(/9,?988\.00.*1 order/)
  expect(screen.queryByText('3 orders')).not.toBeInTheDocument()
})
