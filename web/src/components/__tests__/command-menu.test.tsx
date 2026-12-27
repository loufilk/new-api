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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import {
  afterAll,
  afterEach,
  beforeAll,
  beforeEach,
  expect,
  test,
  vi,
} from 'vitest'

import { SearchProvider } from '@/context/search-provider'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useAuthStore } from '@/stores/auth-store'

import { CommandMenu } from '../command-menu'
import { Search } from '../search'

const adminEntries = ['Channels', 'Models', 'Users', 'Redemption Codes']
const superAdminEntries = [
  'System Info',
  'Plugins',
  'Request processing',
  'System Settings',
]

// jsdom lacks the Web Animations API the menu's scroll area waits on.
const getAnimationsDescriptor = Object.getOwnPropertyDescriptor(
  HTMLElement.prototype,
  'getAnimations'
)

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, 'getAnimations', {
    configurable: true,
    value: () => [],
  })
})

afterAll(() => {
  if (getAnimationsDescriptor) {
    Object.defineProperty(
      HTMLElement.prototype,
      'getAnimations',
      getAnimationsDescriptor
    )
  } else {
    Reflect.deleteProperty(HTMLElement.prototype, 'getAnimations')
  }
})

// A real request would fail here and sign the test account out mid-test.
beforeEach(() => {
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: [] } })
})

afterEach(() => {
  useAuthStore.setState(useAuthStore.getInitialState(), true)
  window.localStorage.clear()
})

async function openSearchAs(role: number, sidebarModulesAdmin = '') {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'alice', role })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(STATUS_QUERY_KEY, {
    SidebarModulesAdmin: sidebarModulesAdmin,
  })
  const router = createRouter({
    routeTree: createRootRoute({
      component: () => (
        <SearchProvider>
          <Search />
          <CommandMenu />
        </SearchProvider>
      ),
    }),
    history: createMemoryHistory({ initialEntries: ['/dashboard/overview'] }),
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )

  await userEvent.click(await screen.findByRole('button', { name: 'Search' }))
  return router
}

async function searchEntriesFor(role: number, sidebarModulesAdmin = '') {
  await openSearchAs(role, sidebarModulesAdmin)
  const options = await screen.findAllByRole('option')
  expect(screen.getAllByRole('dialog')).toHaveLength(1)
  return options.map((option) => option.textContent)
}

test('regular users only find their own console pages in search', async () => {
  const entries = await searchEntriesFor(ROLE.USER)

  expect(entries).toEqual(
    expect.arrayContaining(['API Keys', 'Usage Logs', 'Wallet', 'Account'])
  )
  for (const entry of [...adminEntries, ...superAdminEntries]) {
    expect(entries).not.toContain(entry)
  }
})

test('admins find admin pages in search but not super admin pages', async () => {
  const entries = await searchEntriesFor(ROLE.ADMIN)

  expect(entries).toEqual(expect.arrayContaining(adminEntries))
  for (const entry of superAdminEntries) {
    expect(entries).not.toContain(entry)
  }
})

test('super admins find Request processing right after Plugins', async () => {
  const entries = await searchEntriesFor(ROLE.SUPER_ADMIN)

  expect(entries).toEqual(expect.arrayContaining(superAdminEntries))
  expect(entries.indexOf('Request processing')).toBe(
    entries.indexOf('Plugins') + 1
  )
})

test('pages hidden in the sidebar settings stay out of search', async () => {
  const entries = await searchEntriesFor(
    ROLE.USER,
    JSON.stringify({ personal: { enabled: true, topup: false } })
  )

  expect(entries).not.toContain('Wallet')
  expect(entries).toContain('Account')
})

test('root users find both admin and root pages in search', async () => {
  const entries = await searchEntriesFor(ROLE.SUPER_ADMIN)
  expect(entries).toEqual(
    expect.arrayContaining([...adminEntries, ...superAdminEntries])
  )
})

test('super admins find a single setting and open it where it is', async () => {
  const router = await openSearchAs(ROLE.SUPER_ADMIN)
  await userEvent.type(screen.getByRole('combobox'), 'smtp host')

  const setting = await screen.findByRole('option', { name: /^SMTP Host/ })
  expect(setting).toHaveTextContent('Email & Notifications')
  await userEvent.click(setting)

  await waitFor(() =>
    expect(router.state.location.pathname).toBe(
      '/system-settings/operations/email'
    )
  )
  expect(router.state.location.state.setting).toEqual({
    name: 'SMTP Host',
    shownBy: 'Email sending method',
  })
  // Settings stay out of the address, which ends up in browser histories.
  expect(router.state.location.searchStr).toBe('')
})

test('a setting that moved out of the settings is still found', async () => {
  const router = await openSearchAs(ROLE.SUPER_ADMIN)
  await userEvent.type(screen.getByRole('combobox'), 'group pricing')

  await userEvent.click(
    await screen.findByRole('option', { name: /^Group Pricing/ })
  )

  await waitFor(() => expect(router.state.location.pathname).toBe('/groups'))
})

test('admins who may not open settings find none of them', async () => {
  await openSearchAs(ROLE.ADMIN)
  await userEvent.type(screen.getByRole('combobox'), 'smtp host')

  expect(await screen.findByText('No results found.')).toBeVisible()
  expect(screen.queryByRole('option')).not.toBeInTheDocument()
})
