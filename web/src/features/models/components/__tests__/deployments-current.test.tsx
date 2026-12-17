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
import {
  act,
  cleanup,
  fireEvent,
  render,
  renderHook,
  screen,
  waitFor,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AxiosError } from 'axios'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import * as authSession from '@/lib/auth-session'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import {
  readOwnedDeployment,
  useDeploymentOwner,
} from '../../lib/deployment-session'
import { DeploymentsTable } from '../deployments-table'

const originalAuth = useAuthStore.getState().auth
const setOperator = (id = 3, role: number = ROLE.ADMIN) =>
  useAuthStore.getState().auth.setUser({ id, role, username: 'operator' })
const preview = { id: 'preview', container_name: 'Preview', status: 'running' }
const details = {
  ...preview,
  hardware_id: 1,
  gpus_per_container: 1,
  total_containers: 1,
  locations: [{ id: 1 }],
  container_config: {
    image_url: 'preview:1',
    traffic_port: 80,
    entrypoint: null,
    env_variables: null,
  },
}
const listPath = '/api/deployments/'
const quotePath = '/api/deployments/price-estimation'
const deploymentList = ['deployments', 'list']
const listReply = (name = 'Preview') => ({
  data: {
    success: true,
    data: { items: [{ ...preview, container_name: name }], total: 1 },
  },
})

let client: QueryClient
function gate() {
  let finish!: () => void
  const wait = new Promise<void>((resolve) => {
    finish = resolve
  })
  return { wait, finish }
}
beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  setOperator()
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
  vi.spyOn(api, 'delete').mockResolvedValue({ data: { success: true } })
  vi.spyOn(api, 'post').mockImplementation(async (url) => {
    if (url === quotePath)
      return {
        data: {
          success: true,
          data: { estimation_valid: true, estimated_cost: 4, currency: 'usdc' },
        },
      }
    return { data: { success: true } }
  })
})
afterEach(() => {
  cleanup()
  client.clear()
  vi.restoreAllMocks()
  useAuthStore.setState({ auth: originalAuth })
})
const writes = () => [
  ...vi.mocked(api.put).mock.calls,
  ...vi.mocked(api.delete).mock.calls,
  ...vi.mocked(api.post).mock.calls.filter(([url]) => url !== quotePath),
]
async function mount() {
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const route = createRoute({
    getParentRoute: () => auth,
    path: 'model-management/$section',
    component: DeploymentsTable,
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([route])]),
    history: createMemoryHistory({
      initialEntries: ['/model-management/deployments'],
    }),
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}

type Loader = () => Promise<ReturnType<typeof listReply>>
function stubReads(
  load: Loader = async () => listReply(),
  check = async (_name: string) => ({
    data: { success: true, data: { available: true } },
  }),
  configuration: Record<string, unknown> = { ...details }
) {
  return vi.spyOn(api, 'get').mockImplementation(async (url, options) => {
    if (url === listPath) return await load()
    if (url === '/api/deployments/preview')
      return { data: { success: true, data: configuration } }
    if (url === '/api/deployments/check-name') {
      const params = options?.params
      const name =
        params && typeof params === 'object' && 'name' in params
          ? String(params.name ?? '')
          : ''
      const result = await check(name)
      return { data: { ...result.data, data: { ...result.data.data, name } } }
    }
    throw new Error('Unexpected fixture request')
  })
}
async function openCommand(menu: string, confirm: string) {
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Open menu' }))
  await user.click(await screen.findByRole('menuitem', { name: menu }))
  return screen.findByRole('button', { name: confirm })
}

test.each([
  { menu: 'Delete', confirm: 'Delete' },
  { menu: 'Update configuration', confirm: 'Update' },
  { menu: 'Extend deployment', confirm: 'Extend' },
  { menu: 'Rename deployment', confirm: 'Rename' },
])(
  'retire $menu before an invalidated list resolves with the same row',
  async ({ menu, confirm }) => {
    let listWait = Promise.resolve()
    stubReads(async () => {
      await listWait
      return listReply()
    })
    await mount()
    const button = await openCommand(menu, confirm)
    await waitFor(() => expect(button).toBeEnabled())
    const next = gate()
    listWait = next.wait
    let refresh!: Promise<void>
    act(() => {
      if (confirm === 'Update') fireEvent.click(button)
      refresh = client.invalidateQueries({ queryKey: deploymentList })
      if (confirm !== 'Update') fireEvent.click(button)
    })
    await waitFor(() => expect(button).not.toBeInTheDocument())
    await act(async () => {
      next.finish()
      await refresh
    })
    await screen.findByRole('button', { name: 'Open menu' })
    expect(
      screen.queryByRole('button', { name: confirm })
    ).not.toBeInTheDocument()
    expect(writes()).toEqual([])
  }
)

test.each(['same account role change', 'different account'])(
  'retire network results on %s',
  async (change) => {
    const first = gate()
    const second = gate()
    let call = 0
    const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url !== listPath) throw new Error('Unexpected fixture request')
      if (++call === 1) {
        await first.wait
        return listReply('Previous preview')
      }
      await second.wait
      return listReply('Current preview')
    })
    await mount()
    await waitFor(() => expect(get).toHaveBeenCalledTimes(1))
    const oldSignal = get.mock.calls[0][1]?.signal
    expect(oldSignal?.aborted).toBe(false)
    act(() =>
      change === 'same account role change'
        ? setOperator(3, ROLE.SUPER_ADMIN)
        : setOperator(4)
    )
    await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
    expect(oldSignal?.aborted).toBe(true)
    expect(get.mock.calls[1][1]?.signal).not.toBe(oldSignal)
    await act(async () => {
      first.finish()
      await first.wait
    })
    expect(screen.queryAllByText('Previous preview')).toHaveLength(0)
    expect(
      screen.queryByRole('button', { name: 'Open menu' })
    ).not.toBeInTheDocument()
    await act(async () => {
      second.finish()
      await second.wait
    })
    expect(
      (await screen.findAllByText('Current preview')).length
    ).toBeGreaterThan(0)
    expect(writes()).toEqual([])
  }
)

test('a role downgrade retires the open confirmation without opening a new list', async () => {
  const get = stubReads()
  await mount()
  const button = await openCommand('Delete', 'Delete')
  act(() => {
    setOperator(3, ROLE.USER)
    fireEvent.click(button)
  })
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Permission denied'
  )
  expect(button).not.toBeInTheDocument()
  expect(get).toHaveBeenCalledTimes(1)
  expect(writes()).toEqual([])
})

test('a pending or failed name check cannot rename; explicit retry and confirmation work', async () => {
  const checkGate = gate()
  let failed = true
  stubReads(undefined, async () => {
    await checkGate.wait
    return { data: { success: !failed, data: { available: true } } }
  })
  await mount()
  const button = await openCommand('Rename deployment', 'Rename')
  expect(button).toBeDisabled()
  fireEvent.click(button)
  expect(writes()).toEqual([])
  checkGate.finish()
  const retry = await screen.findByRole('button', { name: 'Retry' })
  expect(button).toBeDisabled()
  failed = false
  fireEvent.click(retry)
  await waitFor(() => expect(button).toBeEnabled())
  fireEvent.change(screen.getByDisplayValue('Preview'), {
    target: { value: 'Edited' },
  })
  await screen.findByText('Name is available')
  await waitFor(() => expect(button).toBeEnabled())
  fireEvent.click(button)
  await waitFor(() =>
    expect(api.put).toHaveBeenCalledWith(
      '/api/deployments/preview/name',
      {
        name: 'Edited',
      },
      expect.objectContaining({ skipAuthRefresh: true })
    )
  )
  expect(api.put).toHaveBeenCalledTimes(1)
})

test('a failed estimate cannot extend; only fresh quote and new click submit', async () => {
  vi.mocked(api.post).mockResolvedValueOnce({ data: { success: false } })
  stubReads()
  await mount()
  const button = await openCommand('Extend deployment', 'Extend')
  expect(button).toBeDisabled()
  const retry = await screen.findByRole('button', { name: 'Retry' })
  expect(button).toBeDisabled()
  expect(writes()).toEqual([])
  fireEvent.click(retry)
  await screen.findByText('4 USDC')
  expect(button).toBeEnabled()
  fireEvent.click(button)
  await waitFor(() =>
    expect(api.post).toHaveBeenCalledWith(
      '/api/deployments/preview/extend',
      {
        duration_hours: 1,
      },
      expect.objectContaining({ skipAuthRefresh: true })
    )
  )
  expect(writes()).toHaveLength(1)
})

test.each([
  {
    menu: 'Update configuration',
    confirm: 'Update',
    fixture: { ...details, id: 'other-preview' },
  },
  {
    menu: 'Update configuration',
    confirm: 'Update',
    fixture: { ...details, container_config: { image_url: 'preview:1' } },
  },
  {
    menu: 'Extend deployment',
    confirm: 'Extend',
    fixture: { ...details, id: 'other-preview' },
  },
  {
    menu: 'Extend deployment',
    confirm: 'Extend',
    fixture: { ...details, locations: [{ id: 0 }] },
  },
])(
  'a mismatched or incomplete $confirm detail cannot dispatch',
  async ({ menu, confirm, fixture }) => {
    stubReads(undefined, undefined, fixture)
    await mount()
    const button = await openCommand(menu, confirm)
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeVisible()
    expect(button).toBeDisabled()
    fireEvent.click(button)
    expect(api.post).not.toHaveBeenCalled()
    expect(writes()).toEqual([])
  }
)

test('an explicitly invalid quote never becomes actionable', async () => {
  vi.mocked(api.post).mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        estimation_valid: false,
        estimated_cost: 4,
        currency: 'usdc',
      },
    },
  })
  stubReads()
  await mount()
  const button = await openCommand('Extend deployment', 'Extend')
  expect(await screen.findByRole('button', { name: 'Retry' })).toBeVisible()
  expect(button).toBeDisabled()
  expect(writes()).toEqual([])
})

test('a mutation 401 retires confirmation and refetches only the list', async () => {
  vi.mocked(api.delete).mockRejectedValueOnce(
    Object.assign(new Error('Unauthorized'), { response: { status: 401 } })
  )
  const reads = stubReads()
  await mount()
  fireEvent.click(await openCommand('Delete', 'Delete'))
  await waitFor(() =>
    expect(api.delete).toHaveBeenCalledWith(
      '/api/deployments/preview',
      expect.objectContaining({ skipAuthRefresh: true, skipErrorHandler: true })
    )
  )
  await waitFor(() =>
    expect(reads.mock.calls.filter(([url]) => url === listPath)).toHaveLength(2)
  )
  await screen.findByRole('button', { name: 'Open menu' })
  expect(
    screen.queryByRole('button', { name: 'Delete' })
  ).not.toBeInTheDocument()
  expect(api.delete).toHaveBeenCalledTimes(1)
})

test('changing an image leaves a valid mixed-type environment untouched', async () => {
  const configuration = {
    ...details,
    container_config: {
      ...details.container_config,
      entrypoint: ['tool', 'arg with space'],
      env_variables: { PORT: 80, READY: true, OPTIONS: { workers: 2 } },
    },
  }
  stubReads(undefined, undefined, configuration)
  await mount()
  const button = await openCommand('Update configuration', 'Update')
  const image = await screen.findByPlaceholderText('ollama/ollama:latest')
  expect(image).toHaveValue('preview:1')
  fireEvent.change(image, { target: { value: 'preview:2' } })
  await waitFor(() => expect(button).toBeEnabled())
  fireEvent.click(button)
  await waitFor(() => expect(api.put).toHaveBeenCalledTimes(1))
  const [url, payload] = vi.mocked(api.put).mock.calls[0]
  expect(url).toBe('/api/deployments/preview')
  expect(payload).toHaveProperty('image_url', 'preview:2')
  expect(payload).not.toHaveProperty('env_variables')
  expect(payload).not.toHaveProperty('entrypoint')
})

test.each([
  { name: 'terminal logout', replacement: false, navigationCount: 1 },
  { name: 'replacement owner', replacement: true, navigationCount: 0 },
])('a scoped deployment GET preserves the existing redirect only for $name', async ({
  replacement,
  navigationCount,
}) => {
  const hook = renderHook(() => useDeploymentOwner())
  const owner = hook.result.current
  hook.unmount()

  let ownedRequest: Promise<unknown> | undefined
  const replace = vi.fn()
  const previousAdapter = api.defaults.adapter
  const refresh = vi.spyOn(authSession, 'refreshAuthentication')
  refresh.mockImplementationOnce(async () => {
    useAuthStore.getState().auth.reset()
    // The authenticated route clears its QueryClient on an owner change.
    client.clear()
    if (replacement) setOperator(9, ROLE.SUPER_ADMIN)
    return { kind: 'anonymous' } as const
  })

  vi.stubGlobal('window', {
    location: { pathname: '/model-management/deployments', replace },
  })
  api.defaults.adapter = async (config) => {
    throw new AxiosError('Unauthorized', 'ERR_BAD_REQUEST', config, undefined, {
      config,
      data: { success: false },
      headers: {},
      status: 401,
      statusText: 'Unauthorized',
    })
  }
  try {
    const list = client.fetchQuery({
      queryKey: ['deployment-logout-fixture'],
      queryFn: ({ signal }) => {
        ownedRequest = readOwnedDeployment(
          owner,
          (requestSignal) => api.get(listPath, { signal: requestSignal }),
          signal
        )
        return ownedRequest
      },
    })
    await expect(list).rejects.toThrow()
    // The actual Axios interceptor can finish after TanStack cancels the query.
    if (!ownedRequest) throw new Error('Expected a deployment read')
    await expect(ownedRequest).rejects.toThrow()
    expect(refresh).toHaveBeenCalledTimes(1)
    expect(replace).toHaveBeenCalledTimes(navigationCount)
    if (navigationCount) expect(replace).toHaveBeenCalledWith('/sign-in')
  } finally {
    api.defaults.adapter = previousAdapter
    vi.unstubAllGlobals()
  }
})
