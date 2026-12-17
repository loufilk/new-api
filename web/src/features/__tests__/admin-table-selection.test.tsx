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
import {
  QueryClient,
  QueryClientProvider,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
  useLocation,
} from '@tanstack/react-router'
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import { toast } from 'sonner'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { useDataTable } from '@/components/data-table'
import { api } from '@/lib/api'
import type { RowSelectionState } from '@/lib/console-table'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import {
  readAdminTable,
  useAdminTableOwner,
  useAdminTableSelection,
  type AdminTableSelection,
} from '../admin-table-selection'
import { handleBatchEnable } from '../channels/lib/channel-actions'
import { DataTableBulkActions as RedemptionsBulkActions } from '../redemption-codes/components/data-table-bulk-actions'
import type { Redemption } from '../redemption-codes/types'

const oldAuth = useAuthStore.getState().auth
let client: QueryClient
let loadPage: (p: number, signal: AbortSignal) => Promise<number[]>
let capture: (selection: AdminTableSelection) => void
const setRole = (role: number) =>
  useAuthStore.getState().auth.setUser({ id: 3, username: 'operator', role })
beforeEach(() => {
  setRole(ROLE.ADMIN)
  client = new QueryClient({
    defaultOptions: { queries: { staleTime: 60_000, retry: false } },
  })
  loadPage = async (p) => [p * 10]
  capture = () => {}
})
afterEach(() => {
  cleanup()
  client.clear()
  useAuthStore.setState({ auth: oldAuth })
  vi.restoreAllMocks()
})

function Probe({ page }: { page: number }) {
  const owner = useAdminTableOwner()
  const queryClient = useQueryClient()
  const key = ['rows', owner, page] as const
  const { data, isSuccess, isFetching, isPlaceholderData } = useQuery({
    queryKey: key,
    enabled: owner !== null,
    queryFn: ({ signal }) =>
      readAdminTable(owner, signal, (owned) => loadPage(page, owned)),
  })
  const selection = useAdminTableSelection(
    owner,
    key,
    isSuccess && !isFetching && !isPlaceholderData
  )
  return (
    <>
      <button
        type='button'
        onClick={() => queryClient.setQueryData(['rows', owner, 2], [20])}
      >
        Seed page two
      </button>
      {data?.map((id) => (
        <label key={id}>
          Row {id}
          <input
            type='checkbox'
            checked={selection.rows[id] ?? false}
            disabled={!selection.ready}
            onChange={(event) => {
              const checked = event.currentTarget.checked
              selection.apply((): RowSelectionState => {
                if (!checked) return {}
                return { [String(id)]: true }
              })
            }}
          />
        </label>
      ))}
      {selection.current && (
        <button
          type='button'
          onClick={() => selection.current && capture(selection.current)}
        >
          Open confirmation
        </button>
      )}
    </>
  )
}
async function mount() {
  const route = createRootRoute({
    validateSearch: (search: Record<string, unknown>) => ({
      page: Number(search.page) || 1,
    }),
    component: function Fixture() {
      const page = useLocation({
        select: (location) =>
          Number(new URLSearchParams(location.searchStr).get('page')) || 1,
      })
      return <Probe page={page} />
    },
  })
  const router = createRouter({
    routeTree: route,
    history: createMemoryHistory({ initialEntries: ['/?page=1'] }),
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return router
}

test('a different cached page starts with no selected row', async () => {
  const router = await mount()
  const first = await screen.findByRole('checkbox', { name: 'Row 10' })
  fireEvent.click(first)
  expect(first).toBeChecked()
  fireEvent.click(screen.getByRole('button', { name: 'Seed page two' }))
  await act(async () => {
    router.history.push('/?page=2')
    await router.load()
  })
  expect(
    await screen.findByRole('checkbox', { name: 'Row 20' })
  ).not.toBeChecked()
  expect(
    screen.queryByRole('button', { name: 'Open confirmation' })
  ).not.toBeInTheDocument()
})

test('a held confirmation cannot dispatch after its query generation changes', async () => {
  const record = vi.fn<(selection: AdminTableSelection) => void>()
  capture = record
  await mount()
  fireEvent.click(await screen.findByRole('checkbox', { name: 'Row 10' }))
  fireEvent.click(screen.getByRole('button', { name: 'Open confirmation' }))
  const held = record.mock.calls[0]?.[0]
  if (!held) throw new Error('Expected a confirmation')
  expect(held.isCurrent()).toBe(true)
  const stub = vi.fn(async () => undefined)
  await act(async () => {
    await client.invalidateQueries({ queryKey: ['rows'] })
  })
  expect(held.isCurrent()).toBe(false)
  await expect(held.run(stub)).rejects.toThrow()
  expect(stub).not.toHaveBeenCalled()
})

test('new role cannot reuse an in-flight read even with the same account', async () => {
  let complete!: () => void
  let firstSignal: AbortSignal | undefined
  const waiting = new Promise<void>((done) => {
    complete = done
  })
  loadPage = vi
    .fn<typeof loadPage>()
    .mockImplementationOnce(async (_, signal) => {
      firstSignal = signal
      await waiting
      return [10]
    })
    .mockResolvedValueOnce([11])
  await mount()
  await waitFor(() => expect(firstSignal?.aborted).toBe(false))
  act(() => setRole(ROLE.SUPER_ADMIN))
  expect(
    await screen.findByRole('checkbox', { name: 'Row 11' })
  ).not.toBeChecked()
  expect(firstSignal?.aborted).toBe(true)
  await act(async () => {
    complete()
    await waiting
  })
  expect(
    screen.queryByRole('checkbox', { name: 'Row 10' })
  ).not.toBeInTheDocument()
})

test.each([
  { label: 'retired page, same owner', change: 'page' },
  { label: 'role rotation', change: 'role' },
  { label: 'same role with changed grants', change: 'grants' },
])(
  'an acknowledged in-flight partial batch refreshes only its owner cache on $label',
  async ({ change }) => {
    const record = vi.fn<(selection: AdminTableSelection) => void>()
    capture = record
    const router = await mount()
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Row 10' }))
    fireEvent.click(screen.getByRole('button', { name: 'Open confirmation' }))
    const token = record.mock.calls[0]?.[0]
    const owner = client.getQueryCache().findAll({ queryKey: ['rows'] })[0]
      ?.queryKey[1]
    if (!token || typeof owner !== 'string')
      throw new Error('Expected selected test rows')
    const cached = ['fixture-lists', owner, 2]
    const unrelated = ['fixture-lists', 'another-owner', 2]
    client.setQueryData(cached, [20])
    client.setQueryData(unrelated, [30])
    let resolve!: () => void
    const reply = new Promise<void>((done) => {
      resolve = done
    })
    const post = vi.spyOn(api, 'post').mockImplementationOnce(async () => {
      await reply
      return { data: { success: true, data: 1 } }
    })
    const ui = vi.fn()
    const response = handleBatchEnable([10, 11], client, ui, {
      isCurrent: token.isCurrent,
      run: token.run,
      reconcile: () => token.invalidateOwnedLists(['fixture-lists'], 1),
      onUnauthorized: vi.fn(),
    })
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    if (change === 'role') act(() => setRole(ROLE.SUPER_ADMIN))
    else if (change === 'grants')
      act(() => {
        const current = useAuthStore.getState().auth.user
        if (!current) throw new Error('Expected signed-in fixture')
        useAuthStore.getState().auth.setUser({
          ...current,
          permissions: {
            ...current.permissions,
            admin_permissions: { channel: { write: false } },
          },
        })
      })
    else {
      await act(async () => {
        router.history.push('/?page=2')
        await router.load()
      })
    }
    expect(token.isCurrent()).toBe(false)
    await act(async () => {
      resolve()
      await response
    })
    expect(client.getQueryState(cached)?.isInvalidated).toBe(change === 'page')
    expect(client.getQueryState(unrelated)?.isInvalidated).toBe(false)
    expect(ui).not.toHaveBeenCalled()
    expect(post).toHaveBeenCalledTimes(1)
  }
)

const syntheticCode: Redemption = {
  id: 1,
  user_id: 1,
  name: 'Mock',
  key: 'synthetic-value',
  status: 1,
  quota: 1,
  created_time: 0,
  redeemed_time: 0,
  expired_time: 0,
  used_user_id: 0,
}

function ClipboardFixture({ selection }: { selection: AdminTableSelection }) {
  const { table } = useDataTable<Redemption>({
    data: [syntheticCode],
    columns: [{ accessorKey: 'name' }],
    rowSelection: { '1': true },
    getRowId: (row) => String(row.id),
  })
  return <RedemptionsBulkActions table={table} selection={selection} />
}

function mockClipboard(writeText?: () => Promise<void>) {
  const originalClipboard = Object.getOwnPropertyDescriptor(
    navigator,
    'clipboard'
  )
  const originalExec = Object.getOwnPropertyDescriptor(document, 'execCommand')
  const fallback = vi.fn()
  Object.defineProperty(navigator, 'clipboard', {
    configurable: true,
    value: writeText ? { writeText } : undefined,
  })
  Object.defineProperty(document, 'execCommand', {
    configurable: true,
    value: fallback,
  })
  return {
    fallback,
    restore: () => {
      if (originalClipboard)
        Object.defineProperty(navigator, 'clipboard', originalClipboard)
      else Reflect.deleteProperty(navigator, 'clipboard')
      if (originalExec)
        Object.defineProperty(document, 'execCommand', originalExec)
      else Reflect.deleteProperty(document, 'execCommand')
    },
  }
}

async function renderClipboardFixture() {
  let current = true
  const fixture: AdminTableSelection = {
    generation: 1,
    rows: { '1': true },
    isCurrent: () => current,
    invalidateOwnedLists: vi.fn(),
    run: async () => {
      throw new Error('Copy must not send a business write')
    },
  }
  render(
    <QueryClientProvider client={client}>
      <ClipboardFixture selection={fixture} />
    </QueryClientProvider>
  )
  const button = await screen.findByRole('button', {
    name: 'Copy selected codes',
  })
  return {
    button,
    retire: () => {
      current = false
    },
  }
}

test.each([true, false])(
  'redemption copy checks the live selection at click time: %s',
  async (current) => {
    const write = vi.fn(() => Promise.resolve())
    const clipboard = mockClipboard(write)
    try {
      const { button, retire } = await renderClipboardFixture()
      if (!current) retire()
      fireEvent.click(button)
      if (current) {
        await screen.findByRole('button', { name: 'Copied' })
        expect(write).toHaveBeenCalledTimes(1)
        expect(write).toHaveBeenCalledWith('Mock\tsynthetic-value')
      } else expect(write).not.toHaveBeenCalled()
      expect(clipboard.fallback).not.toHaveBeenCalled()
    } finally {
      clipboard.restore()
    }
  }
)

test.each(['unsupported', 'permission denied', 'canceled'])(
  'redemption copy failure ends the gesture without fallback: %s',
  async (failure) => {
    const write = vi.fn(async (): Promise<void> => {
      throw new DOMException(
        'Synthetic clipboard response',
        failure === 'canceled' ? 'AbortError' : 'NotAllowedError'
      )
    })
    const clipboard = mockClipboard(
      failure === 'unsupported' ? undefined : write
    )
    const notify = vi.spyOn(toast, 'error').mockImplementation(() => '')
    try {
      const { button } = await renderClipboardFixture()
      fireEvent.click(button)
      await waitFor(() => expect(notify).toHaveBeenCalledTimes(1))
      expect(write).toHaveBeenCalledTimes(failure === 'unsupported' ? 0 : 1)
      expect(clipboard.fallback).not.toHaveBeenCalled()
      expect(screen.queryByRole('button', { name: 'Copied' })).toBeNull()
      if (failure !== 'unsupported') {
        write.mockResolvedValueOnce(undefined)
        fireEvent.click(button)
        await screen.findByRole('button', { name: 'Copied' })
        expect(write).toHaveBeenCalledTimes(2)
        expect(clipboard.fallback).not.toHaveBeenCalled()
      }
    } finally {
      clipboard.restore()
    }
  }
)

test.each(['success', 'canceled'])(
  'redemption copy does not react to old selection completion: %s',
  async (outcome) => {
    let complete = () => {}
    const result = new Promise<void>((resolve, reject) => {
      complete = () =>
        outcome === 'success'
          ? resolve()
          : reject(new DOMException('Synthetic cancellation', 'AbortError'))
    })
    const write = vi.fn(() => result)
    const clipboard = mockClipboard(write)
    const notify = vi.spyOn(toast, 'error').mockImplementation(() => '')
    try {
      const { button, retire } = await renderClipboardFixture()
      fireEvent.click(button)
      fireEvent.click(button)
      expect(write).toHaveBeenCalledTimes(1)
      retire()
      await act(async () => {
        complete()
        await result.catch(() => {})
      })
      fireEvent.click(button)
      expect(write).toHaveBeenCalledTimes(1)
      expect(clipboard.fallback).not.toHaveBeenCalled()
      expect(notify).not.toHaveBeenCalled()
      expect(screen.queryByRole('button', { name: 'Copied' })).toBeNull()
    } finally {
      clipboard.restore()
    }
  }
)
