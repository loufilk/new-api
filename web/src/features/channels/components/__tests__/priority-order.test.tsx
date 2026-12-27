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
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api, type ApiRequestConfig } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { CHANNEL_PRIORITY_GUIDE_KEYS } from '../../constants'
import type {
  PriorityMove,
  PriorityOrder,
} from '../../lib/channel-priority-order'
import type { Channel } from '../../types'
import { ChannelsDialogs } from '../channels-dialogs'
import { ChannelsPrimaryButtons } from '../channels-primary-buttons'
import { ChannelsProvider } from '../channels-provider'
import { ChannelsTable } from '../channels-table'

const initial: PriorityOrder = {
  revision: 'initial',
  items: [
    { id: 1, priority: 100 },
    { id: 2, priority: 80 },
    { id: 3, priority: 0 },
  ],
  changes: [],
}
const applied: PriorityOrder = {
  revision: 'applied',
  items: [
    { id: 1, priority: 100 },
    { id: 2, priority: 80 },
    { id: 3, priority: 90 },
  ],
  changes: [{ id: 3, previous: 0, priority: 90 }],
}
let current: PriorityOrder
let requests: PriorityMove[]
let failSave: boolean
const pointerMethods = [
  'setPointerCapture',
  'releasePointerCapture',
  'hasPointerCapture',
] as const
const originalPointerMethods = pointerMethods.map(
  (name) =>
    [
      name,
      Object.getOwnPropertyDescriptor(HTMLElement.prototype, name),
    ] as const
)
afterEach(() => {
  vi.unstubAllGlobals()
  for (const [name, descriptor] of originalPointerMethods) {
    if (descriptor) {
      Object.defineProperty(HTMLElement.prototype, name, descriptor)
    } else Reflect.deleteProperty(HTMLElement.prototype, name)
  }
  localStorage.clear()
})

function channel(item: { id: number; priority: number | null }): Channel {
  return {
    id: item.id,
    priority: item.priority,
    name: `Channel ${item.id}`,
    type: 1,
    status: 1,
    group: 'default',
    models: 'test-model',
    weight: 10,
    balance: 0,
    response_time: 0,
    test_time: 0,
    channel_info: {},
  } as Channel
}

beforeEach(() => {
  current = initial
  requests = []
  failSave = false
  localStorage.clear()
  for (const key of Object.values(CHANNEL_PRIORITY_GUIDE_KEYS)) {
    localStorage.setItem(key, 'seen')
  }
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'test',
    display_name: 'Test',
    role: 100,
    group: 'default',
  })
  vi.spyOn(api, 'get').mockImplementation(
    async (url, config?: ApiRequestConfig) => {
      if (url === '/api/channel/priority/order') {
        return { data: { success: true, data: current } }
      }
      if (url === '/api/channel' || url === '/api/channel/search') {
        const field = config?.params?.sort_by ?? 'priority'
        const desc = config?.params?.sort_order !== 'asc'
        const items = current.items
          .map(channel)
          .sort(
            (a, b) =>
              ((Number(a[field as keyof Channel]) || 0) -
                (Number(b[field as keyof Channel]) || 0)) *
                (desc ? -1 : 1) || b.id - a.id
          )
        return {
          data: {
            success: true,
            data: { items, total: 3, type_counts: { 1: 3 } },
          },
        }
      }
      if (url === '/api/group/') {
        return { data: { success: true, data: ['default'] } }
      }
      return { data: { success: true, data: [] } }
    }
  )
  vi.spyOn(api, 'post').mockImplementation(async (url, body) => {
    if (url !== '/api/channel/priority/reorder') {
      return { data: { success: true } }
    }
    const move = body as PriorityMove
    requests.push(move)
    if (failSave && !move.preview) {
      return {
        data: {
          success: false,
          message: 'Channel priorities changed. Refresh and try again.',
        },
      }
    }
    const joined: PriorityOrder = {
      revision: 'joined',
      items: [
        { id: 1, priority: 100 },
        { id: 2, priority: 80 },
        { id: 3, priority: 80 },
      ],
      changes: [{ id: 3, previous: 0, priority: 80 }],
    }
    let result = applied
    if (move.restore) result = initial
    else if (move.position === 'same') result = joined
    if (!move.preview) current = result
    return { data: { success: true, data: result } }
  })
})

type User = ReturnType<typeof userEvent.setup>

async function openMoreActions(user: User) {
  await user.click(
    within(screen.getByRole('banner')).getByRole('button', {
      name: 'More actions',
    })
  )
}

async function openDragModeItem(user: User) {
  await openMoreActions(user)
  return screen.findByRole('menuitemcheckbox', { name: /^Drag mode/ })
}

async function openSortMenu(user: User) {
  await openMoreActions(user)
  await user.click(await screen.findByRole('menuitem', { name: /^Sort by/ }))
  await screen.findByRole('menuitemradio', { name: 'Descending' })
}

async function closeMenus(user: User) {
  while (screen.queryAllByRole('menu').length > 0) {
    await user.keyboard('{Escape}')
    await act(() => new Promise((resolve) => setTimeout(resolve, 0)))
  }
}

async function mount(
  view: 'table' | 'card' = 'card',
  enabled = true,
  dialogs = false
) {
  localStorage.setItem('channels:view-mode', view)
  const root = createRootRoute()
  const authenticated = createRoute({
    getParentRoute: () => root,
    id: '_authenticated',
  })
  const channels = createRoute({
    getParentRoute: () => authenticated,
    path: '/channels/',
    validateSearch: (search) => ({ page: 1, pageSize: 10, ...search }),
    component: () => (
      <ChannelsProvider>
        <header>
          <ChannelsPrimaryButtons />
        </header>
        <ChannelsTable />
        {dialogs && <ChannelsDialogs />}
      </ChannelsProvider>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([authenticated.addChildren([channels])]),
    history: createMemoryHistory({ initialEntries: ['/channels/'] }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  await screen.findByRole('button', { name: 'More actions' })
  await waitFor(() => expect(orderInView()).not.toHaveLength(0))
  if (enabled) {
    const user = userEvent.setup()
    await user.click(await openDragModeItem(user))
    await screen.findByRole('button', { name: 'Reorder channel 3' })
  }
  return { client, router }
}

function orderInView() {
  return [...document.querySelectorAll<HTMLElement>('[data-sortable-id]')].map(
    (element) => element.dataset.sortableId
  )
}

test.each(['table', 'card'] as const)(
  'drag mode explains itself with the tutorial of the %s view',
  async (view) => {
    localStorage.removeItem(CHANNEL_PRIORITY_GUIDE_KEYS[view])
    await mount(view, false)
    const user = userEvent.setup()
    await user.click(await openDragModeItem(user))
    const guide = within(await screen.findByRole('dialog'))
    expect(
      guide.getByRole('list', {
        name: view === 'card' ? 'Card view' : 'Table view',
      })
    ).toBeVisible()
    await user.click(guide.getByRole('button', { name: 'Got it' }))
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )
    expect(
      screen.getByRole('button', { name: 'Finish reordering' })
    ).toBeVisible()
    expect(requests).toEqual([])
  }
)

test.each(['table', 'card'] as const)(
  '%s keyboard reorder saves priority and undo restores it',
  async (view) => {
    await mount(view)
    const user = userEvent.setup()
    fireEvent.keyDown(
      screen.getByRole('button', { name: 'Reorder channel 3' }),
      { key: 'ArrowUp' }
    )
    await screen.findByRole('button', { name: 'Undo' })
    await waitFor(() =>
      expect(orderInView()).toEqual(['channel:1', 'channel:3', 'channel:2'])
    )
    expect(requests.filter((request) => !request.preview)).toEqual([
      { id: 3, target_id: 2, position: 'before', revision: 'initial' },
    ])
    await user.click(screen.getByRole('button', { name: 'Undo' }))
    await waitFor(() =>
      expect(orderInView()).toEqual(['channel:1', 'channel:2', 'channel:3'])
    )
    expect(requests.at(-1)).toEqual({
      revision: 'applied',
      restore: [{ id: 3, previous: 90, priority: 0 }],
    })
  }
)

test('switching sort exits reorder mode without automatically reopening it', async () => {
  await mount()
  const user = userEvent.setup()
  await openSortMenu(user)
  fireEvent.click(screen.getByRole('menuitemradio', { name: 'ID' }))
  await waitFor(() =>
    expect(
      screen.getByRole('menuitemcheckbox', { name: /^Drag mode/ })
    ).toHaveAttribute('aria-disabled', 'true')
  )
  expect(screen.getByText('Sort by priority to drag channels')).toBeVisible()
  fireEvent.click(screen.getByRole('menuitemradio', { name: 'Priority' }))
  await waitFor(() =>
    expect(
      screen.getByRole('menuitemcheckbox', { name: 'Drag mode' })
    ).not.toHaveAttribute('aria-disabled', 'true')
  )
  expect(
    screen.getByRole('menuitemcheckbox', { name: 'Drag mode' })
  ).not.toBeChecked()
  await closeMenus(user)
  expect(
    screen.queryByRole('button', { name: 'Reorder channel 3' })
  ).not.toBeInTheDocument()
  expect(requests).toEqual([])
})

test('failed save restores the visible order and does not offer undo', async () => {
  failSave = true
  await mount()
  fireEvent.keyDown(screen.getByRole('button', { name: 'Reorder channel 3' }), {
    key: 'ArrowUp',
  })
  await waitFor(() => expect(requests).toHaveLength(1))
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Reorder channel 3' })
    ).toBeEnabled()
  )
  expect(orderInView()).toEqual(['channel:1', 'channel:2', 'channel:3'])
  expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
})

test('card and table views share the saved order', async () => {
  await mount()
  const user = userEvent.setup()
  fireEvent.keyDown(screen.getByRole('button', { name: 'Reorder channel 3' }), {
    key: 'ArrowUp',
  })
  await screen.findByRole('button', { name: 'Undo' })
  screen.getByRole('button', { name: 'View' }).focus()
  await user.keyboard('{Enter}')
  const tableView = await screen.findByRole('menuitemradio', {
    name: 'Table view',
  })
  await waitFor(() => expect(tableView).toHaveFocus())
  expect(screen.getByRole('menuitemradio', { name: 'Card view' })).toBeChecked()
  await user.keyboard('{Enter}')
  await screen.findByRole('table')
  expect(tableView).toBeChecked()
  expect(
    screen.getByRole('menuitemradio', { name: 'Card view' })
  ).not.toBeChecked()
  expect(orderInView()).toEqual(['channel:1', 'channel:3', 'channel:2'])
})

test('mobile view controls stay available with the filter panel collapsed', async () => {
  const original = window.matchMedia
  vi.spyOn(window, 'matchMedia').mockImplementation((query) => ({
    ...original(query),
    matches: query === '(max-width: 640px)',
  }))
  await mount('card', false)
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Collapse' }))
  expect(
    screen.queryByPlaceholderText('Filter by name, ID, or key...')
  ).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Refresh' })).toBeVisible()
  expect(await openDragModeItem(user)).toBeVisible()
  await closeMenus(user)
  await user.click(screen.getByRole('button', { name: 'View' }))
  await user.click(
    await screen.findByRole('menuitemradio', { name: 'Table view' })
  )
  expect(await screen.findByRole('table')).toBeInTheDocument()
  expect(
    screen.queryByRole('menuitemcheckbox', { name: 'Resize columns' })
  ).not.toBeInTheDocument()
  expect(
    await screen.findByRole('menuitemcheckbox', { name: 'Weight' })
  ).toBeVisible()
})

function pointerGeometry(cardColumns = 3) {
  class TestPointerEvent extends MouseEvent {
    pointerId: number
    constructor(type: string, init: PointerEventInit) {
      super(type, init)
      this.pointerId = init.pointerId ?? 1
    }
  }
  vi.stubGlobal('PointerEvent', TestPointerEvent)
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(
    function (this: HTMLElement) {
      if (this.dataset.sortableId) {
        const index = [
          ...document.querySelectorAll('[data-sortable-id]'),
        ].indexOf(this)
        if (this.tagName === 'TR') {
          return new DOMRect(0, 100 + index * 60, 1000, 60)
        }
        return new DOMRect(
          (index % cardColumns) * 320,
          100 + Math.floor(index / cardColumns) * 220,
          300,
          200
        )
      }
      return new DOMRect(0, 0, 1200, 800)
    }
  )
  for (const name of [
    'setPointerCapture',
    'releasePointerCapture',
    'hasPointerCapture',
  ]) {
    Object.defineProperty(HTMLElement.prototype, name, {
      configurable: true,
      value: () => false,
    })
  }
}

test.each([
  {
    startY: 174,
    jitterY: 169,
    position: 'same',
    hint: 'Release to join priority 80',
  },
  {
    startY: 165,
    jitterY: 171,
    position: 'before',
    hint: 'Release to insert a new priority tier',
  },
] as const)(
  'table preserves $position mode through small pointer movements',
  async ({ startY, jitterY, position, hint }) => {
    await mount('table')
    pointerGeometry()
    const scope = screen.getByRole('region', { name: 'Channels' })
    fireEvent.pointerDown(
      screen.getByRole('button', { name: 'Reorder channel 3' }),
      { pointerId: 1, button: 0, clientX: 20, clientY: 250 }
    )
    fireEvent.pointerMove(scope, { pointerId: 1, clientX: 20, clientY: startY })
    await screen.findByText(hint)
    fireEvent.pointerMove(scope, {
      pointerId: 1,
      clientX: 20,
      clientY: jitterY,
    })
    fireEvent.pointerUp(scope, { pointerId: 1, clientX: 20, clientY: jitterY })
    await screen.findByRole('button', { name: 'Undo' })
    expect(requests.filter((request) => !request.preview)).toEqual([
      { id: 3, target_id: 2, position, revision: 'initial' },
    ])
  }
)

test('the compact table preview respects masked channel names', async () => {
  await mount('table')
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'View' }))
  await user.click(
    await screen.findByRole('menuitemcheckbox', { name: 'Hide sensitive data' })
  )
  await closeMenus(user)
  pointerGeometry()
  const scope = screen.getByRole('region', { name: 'Channels' })
  fireEvent.pointerDown(
    screen.getByRole('button', { name: 'Reorder channel 3' }),
    { pointerId: 1, button: 0, clientX: 20, clientY: 250 }
  )
  fireEvent.pointerMove(scope, { pointerId: 1, clientX: 20, clientY: 190 })
  await screen.findByText('Release to join priority 80')
  const ghost = document.querySelector('[data-origin-x]')
  expect(ghost).not.toHaveTextContent('Channel 3')
  expect(ghost).toHaveTextContent('••••')
  fireEvent.keyDown(window, { key: 'Escape' })
  expect(requests.filter((request) => !request.preview)).toEqual([])
})

test('table targets stay in place and the compact preview leaves the target rows visible', async () => {
  await mount('table')
  pointerGeometry()
  const scope = screen.getByRole('region', { name: 'Channels' })
  fireEvent.pointerDown(
    screen.getByRole('button', { name: 'Reorder channel 3' }),
    { pointerId: 1, button: 0, clientX: 20, clientY: 250 }
  )
  fireEvent.pointerMove(scope, { pointerId: 1, clientX: 20, clientY: 105 })
  await screen.findByText('Release to insert a new priority tier')
  for (const row of document.querySelectorAll<HTMLElement>(
    '[data-sortable-id]'
  )) {
    expect(row.style.transform).toBe('')
  }
  const ghost = document.querySelector<HTMLElement>('[data-origin-x]')
  expect(ghost?.querySelector('tr')).toBeNull()
  expect(
    Number.parseFloat(ghost?.style.width ?? 'Infinity')
  ).toBeLessThanOrEqual(320)
  expect(ghost).toHaveTextContent('Channel 3')
  fireEvent.pointerMove(scope, { pointerId: 1, clientX: 20, clientY: 190 })
  await screen.findByText('Release to join priority 80')
  fireEvent.pointerUp(scope, { pointerId: 1, clientX: 20, clientY: 190 })
  await screen.findByRole('button', { name: 'Undo' })
  expect(requests.filter((request) => !request.preview)).toEqual([
    { id: 3, target_id: 2, position: 'same', revision: 'initial' },
  ])
  for (const row of document.querySelectorAll<HTMLElement>(
    '[data-sortable-id]'
  )) {
    expect(row.style.transform).toBe('')
  }
})

test('dropping below the table rows cancels instead of selecting a distant row', async () => {
  await mount('table')
  pointerGeometry()
  const scope = screen.getByRole('region', { name: 'Channels' })
  fireEvent.pointerDown(
    screen.getByRole('button', { name: 'Reorder channel 3' }),
    { pointerId: 1, button: 0, clientX: 20, clientY: 250 }
  )
  fireEvent.pointerMove(scope, { pointerId: 1, clientX: 20, clientY: 190 })
  await screen.findByText('Release to join priority 80')
  fireEvent.pointerMove(scope, { pointerId: 1, clientX: 20, clientY: 400 })
  await waitFor(() =>
    expect(
      screen.queryByText('Release to join priority 80')
    ).not.toBeInTheDocument()
  )
  fireEvent.pointerUp(scope, { pointerId: 1, clientX: 20, clientY: 400 })
  await waitFor(() =>
    expect(document.querySelector('[data-origin-x]')).not.toBeInTheDocument()
  )
  expect(requests.filter((request) => !request.preview)).toEqual([])
})

test('a card alone on the last grid row still uses horizontal edge targets', async () => {
  await mount()
  pointerGeometry(2)
  const scope = screen.getByRole('region', { name: 'Channels' })
  fireEvent.pointerDown(
    screen.getByRole('button', { name: 'Reorder channel 3' }),
    { pointerId: 1, button: 0, clientX: 20, clientY: 350 }
  )
  fireEvent.pointerMove(scope, { pointerId: 1, clientX: 340, clientY: 150 })
  await screen.findByText('Release to insert a new priority tier')
  fireEvent.pointerUp(scope, { pointerId: 1, clientX: 340, clientY: 150 })
  await screen.findByRole('button', { name: 'Undo' })
  expect(requests.filter((request) => !request.preview)).toEqual([
    { id: 3, target_id: 2, position: 'before', revision: 'initial' },
  ])
})

test('a quick card pointer drag saves even when released before an animation frame', async () => {
  await mount()
  pointerGeometry()
  const handle = screen.getByRole('button', { name: 'Reorder channel 3' })
  const scope = screen.getByRole('region', { name: 'Channels' })
  fireEvent.pointerDown(handle, {
    pointerId: 1,
    button: 0,
    clientX: 660,
    clientY: 130,
  })
  fireEvent.pointerMove(scope, { pointerId: 1, clientX: 340, clientY: 150 })
  fireEvent.pointerUp(scope, { pointerId: 1, clientX: 340, clientY: 150 })
  fireEvent.lostPointerCapture(scope, { pointerId: 1 })
  await screen.findByRole('button', { name: 'Undo' })
  expect(requests.filter((request) => !request.preview)).toEqual([
    { id: 3, target_id: 2, position: 'before', revision: 'initial' },
  ])
  await waitFor(() =>
    expect(document.querySelector('[data-origin-x]')).not.toBeInTheDocument()
  )
  vi.unstubAllGlobals()
})

test('Escape cancels a card drag without saving and removes its ghost', async () => {
  await mount()
  pointerGeometry()
  const scope = screen.getByRole('region', { name: 'Channels' })
  fireEvent.pointerDown(
    screen.getByRole('button', { name: 'Reorder channel 3' }),
    { pointerId: 1, button: 0, clientX: 660, clientY: 130 }
  )
  fireEvent.pointerMove(scope, { pointerId: 1, clientX: 340, clientY: 150 })
  await waitFor(() =>
    expect(document.querySelector('[data-origin-x]')).toBeInTheDocument()
  )
  fireEvent.keyDown(window, { key: 'Escape' })
  await waitFor(() =>
    expect(document.querySelector('[data-origin-x]')).not.toBeInTheDocument()
  )
  expect(requests.filter((request) => !request.preview)).toEqual([])
  expect(orderInView()).toEqual(['channel:1', 'channel:2', 'channel:3'])
  vi.unstubAllGlobals()
})

test('moving from a card edge to its center joins the tier despite the moving placeholder', async () => {
  await mount()
  pointerGeometry()
  const scope = screen.getByRole('region', { name: 'Channels' })
  fireEvent.pointerDown(
    screen.getByRole('button', { name: 'Reorder channel 3' }),
    { pointerId: 1, button: 0, clientX: 660, clientY: 130 }
  )
  fireEvent.pointerMove(scope, { pointerId: 1, clientX: 340, clientY: 150 })
  await waitFor(() =>
    expect(document.querySelector('[data-origin-x]')).toBeInTheDocument()
  )
  expect(orderInView()).toEqual(['channel:1', 'channel:2', 'channel:3'])
  expect(requests.every((request) => request.preview)).toBe(true)
  fireEvent.pointerMove(scope, { pointerId: 1, clientX: 470, clientY: 150 })
  fireEvent.pointerUp(scope, { pointerId: 1, clientX: 470, clientY: 150 })
  await screen.findByRole('button', { name: 'Undo' })
  expect(requests.filter((request) => !request.preview)).toEqual([
    { id: 3, target_id: 2, position: 'same', revision: 'initial' },
  ])
  await waitFor(() =>
    expect(document.querySelector('[data-origin-x]')).not.toBeInTheDocument()
  )
  vi.unstubAllGlobals()
})

test('tag grouping disables reorder mode', async () => {
  localStorage.setItem('enable-tag-mode', 'true')
  await mount('card', false)
  const user = userEvent.setup()
  expect(await openDragModeItem(user)).toHaveAttribute('aria-disabled', 'true')
  expect(
    screen.getByText('Disable tag grouping to drag channels')
  ).toBeVisible()
  expect(requests).toEqual([])
})

test.each(['table', 'card'] as const)(
  '%s drag handles are hidden by default',
  async (view) => {
    await mount(view, false)
    expect(
      screen.queryByRole('button', { name: 'Reorder channel 3' })
    ).not.toBeInTheDocument()
    expect(await openDragModeItem(userEvent.setup())).not.toBeChecked()
  }
)

test.each(['table', 'card'] as const)(
  '%s reordering can be explicitly enabled and finished',
  async (view) => {
    await mount(view, false)
    const user = userEvent.setup()
    await user.click(await openDragModeItem(user))
    expect(
      await screen.findByRole('button', { name: 'Reorder channel 3' })
    ).toBeEnabled()
    await user.click(screen.getByRole('button', { name: 'Finish reordering' }))
    expect(
      screen.queryByRole('button', { name: 'Reorder channel 3' })
    ).not.toBeInTheDocument()
    expect(requests).toEqual([])
    expect(api.get).not.toHaveBeenCalledWith('/api/channel/priority/order')
  }
)

test('the page header offers creating and one menu, and modes only while they are on', async () => {
  await mount('card', false)
  const user = userEvent.setup()
  const header = within(screen.getByRole('banner'))
  const names = () =>
    header
      .getAllByRole('button')
      .map((item) => item.getAttribute('aria-label') ?? item.textContent)
  expect(names()).toEqual(['Create ChannelCreate', 'More actions'])

  for (const mode of ['Batch Operations', 'Tag Mode']) {
    await openMoreActions(user)
    await user.click(
      await screen.findByRole('menuitemcheckbox', { name: mode })
    )
    await user.click(
      await header.findByRole('button', { name: `Exit ${mode}` })
    )
    expect(names()).toEqual(['Create ChannelCreate', 'More actions'])
  }
})

test('the sort menu honors the saved ID preference and changes the shared sort direction', async () => {
  localStorage.setItem('channels-id-sort', 'true')
  await mount('card', false)
  await waitFor(() =>
    expect(orderInView()).toEqual(['channel:3', 'channel:2', 'channel:1'])
  )
  const user = userEvent.setup()
  await openSortMenu(user)
  expect(screen.getByRole('menuitemradio', { name: 'ID' })).toBeChecked()
  fireEvent.click(screen.getByRole('menuitemradio', { name: 'Ascending' }))
  await waitFor(() =>
    expect(orderInView()).toEqual(['channel:1', 'channel:2', 'channel:3'])
  )
  expect(
    screen.getByRole('menuitemcheckbox', { name: /^Drag mode/ })
  ).toHaveAttribute('aria-disabled', 'true')
})

test('column resizing handles stay hidden until the view menu turns them on', async () => {
  await mount('table', false)
  const user = userEvent.setup()
  const region = screen.getByRole('region', { name: 'Channels' })
  expect(region).toHaveClass('[&_[data-column-resizer]]:hidden')
  await user.click(screen.getByRole('button', { name: 'View' }))
  await user.click(
    await screen.findByRole('menuitemcheckbox', { name: 'Resize columns' })
  )
  expect(region).not.toHaveClass('[&_[data-column-resizer]]:hidden')
})

test('names can be masked from the view menu', async () => {
  await mount('table', false)
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'View' }))
  await user.click(
    await screen.findByRole('menuitemcheckbox', { name: 'Hide sensitive data' })
  )
  expect(screen.queryByText('Channel 3')).not.toBeInTheDocument()
})

test('a row shows priority and weight as text and edits both from its menu', async () => {
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  await mount('table', false, true)
  const user = userEvent.setup()
  const row = document.querySelector<HTMLElement>(
    '[data-sortable-id="channel:3"]'
  )
  if (!row) throw new Error('row missing')
  expect(
    within(row)
      .getAllByRole('button')
      .map((button) => button.textContent)
  ).toEqual(['Open menu'])
  expect(within(row).getAllByRole('switch')).toHaveLength(1)

  await user.click(within(row).getByRole('button', { name: 'Open menu' }))
  await user.click(
    await screen.findByRole('menuitem', { name: 'Priority and weight' })
  )
  const dialog = within(
    await screen.findByRole('dialog', { name: 'Priority and weight' })
  )
  const priority = dialog.getByLabelText('Priority')
  expect(priority).toHaveValue(0)
  expect(dialog.getByLabelText('Weight')).toHaveValue(10)
  await user.clear(priority)
  await user.type(priority, '35')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/channel/',
      { id: 3, priority: 35 },
      expect.anything()
    )
  )
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
})

test('a failed priority change keeps the dialog and its draft', async () => {
  vi.spyOn(api, 'put').mockResolvedValue({
    data: { success: false, message: 'Denied' },
  })
  await mount('table', false, true)
  const user = userEvent.setup()
  await user.click(screen.getAllByRole('button', { name: 'Open menu' })[0])
  await user.click(
    await screen.findByRole('menuitem', { name: 'Priority and weight' })
  )
  const weight = await screen.findByLabelText('Weight')
  await user.clear(weight)
  await user.type(weight, '7')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled()
  )
  expect(screen.getByLabelText('Weight')).toHaveValue(7)
})

test('a tag whose channels differ keeps the values that were left empty', async () => {
  localStorage.setItem('enable-tag-mode', 'true')
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const baseGet = vi.mocked(api.get).getMockImplementation()
  vi.mocked(api.get).mockImplementation(async (url, config) => {
    if (url === '/api/channel') {
      const items = current.items.map((item) => ({
        ...channel(item),
        tag: 'team',
      }))
      return { data: { success: true, data: { items, total: 3 } } }
    }
    return baseGet?.(url, config)
  })
  await mount('table', false, true)
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Open menu' }))
  await user.click(
    await screen.findByRole('menuitem', { name: 'Priority and weight' })
  )
  expect(await screen.findByLabelText('Priority')).toHaveValue(null)
  const weight = screen.getByLabelText('Weight')
  expect(weight).toHaveValue(10)
  await user.clear(weight)
  await user.type(weight, '4')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/channel/tag',
      { tag: 'team', weight: 4 },
      expect.anything()
    )
  )
})

test('the compact more-actions button opens by keyboard and restores focus on Escape', async () => {
  await mount('card', false)
  const user = userEvent.setup()
  const more = within(screen.getByRole('banner')).getByRole('button', {
    name: 'More actions',
  })
  more.focus()
  await user.keyboard('{Enter}')
  expect(more).toHaveAttribute('aria-expanded', 'true')
  expect(
    await screen.findByRole('menuitem', { name: 'Test All Channels' })
  ).toBeVisible()
  await user.keyboard('{Escape}')
  await waitFor(() => expect(more).toHaveFocus())
  expect(more).toHaveAttribute('aria-expanded', 'false')
})

test('sorting a table column updates the sort menu and remains active in card view', async () => {
  await mount('table', false)
  const user = userEvent.setup()
  await user.click(
    within(screen.getByRole('table')).getByRole('button', {
      name: 'Name',
    })
  )
  await user.click(await screen.findByRole('menuitem', { name: 'Asc' }))
  await user.click(screen.getByRole('button', { name: 'View' }))
  await user.click(
    await screen.findByRole('menuitemradio', { name: 'Card view' })
  )
  await closeMenus(user)
  await openSortMenu(user)
  expect(screen.getByRole('menuitemradio', { name: 'Name' })).toBeChecked()
  expect(screen.getByRole('menuitemradio', { name: 'Ascending' })).toBeChecked()
})

test('dropping onto a card that moved into the original slot joins its priority tier', async () => {
  await mount()
  pointerGeometry()
  const scope = screen.getByRole('region', { name: 'Channels' })
  fireEvent.pointerDown(
    screen.getByRole('button', { name: 'Reorder channel 3' }),
    { pointerId: 1, button: 0, clientX: 660, clientY: 130 }
  )
  fireEvent.pointerMove(scope, { pointerId: 1, clientX: 20, clientY: 150 })
  await waitFor(() =>
    expect(document.querySelector('[data-origin-x]')).toBeInTheDocument()
  )
  // Channel 2 now occupies the last slot that channel 3 originally occupied.
  fireEvent.pointerMove(scope, { pointerId: 1, clientX: 790, clientY: 150 })
  await waitFor(() =>
    expect(screen.getByRole('status')).toHaveTextContent(
      'Join the same priority tier'
    )
  )
  expect(
    document.querySelector(
      '[data-origin-x] [data-column-id="priority"] [data-slot="numeric-spinner-value"]'
    )
  ).toHaveTextContent('80')
  expect(
    document.querySelector('[data-sortable-id="channel:2"]')
  ).toHaveAttribute('data-priority-drop', 'same')
  fireEvent.pointerUp(scope, { pointerId: 1, clientX: 790, clientY: 150 })
  await screen.findByRole('button', { name: 'Undo' })
  expect(requests.filter((request) => !request.preview)).toEqual([
    { id: 3, target_id: 2, position: 'same', revision: 'initial' },
  ])
})

test.each(['table', 'card'] as const)(
  '%s keeps a held tier preview until Escape cancels it',
  async (view) => {
    await mount(view)
    pointerGeometry()
    const scope = screen.getByRole('region', { name: 'Channels' })
    const source = document.querySelector(
      '[data-sortable-id="channel:3"]'
    ) as HTMLElement
    const start =
      view === 'table'
        ? { clientX: 20, clientY: 250 }
        : { clientX: 660, clientY: 130 }
    const target =
      view === 'table'
        ? { clientX: 20, clientY: 190 }
        : { clientX: 470, clientY: 150 }
    fireEvent.pointerDown(
      screen.getByRole('button', { name: 'Reorder channel 3' }),
      { pointerId: 1, button: 0, ...start }
    )
    fireEvent.pointerMove(scope, { pointerId: 1, ...target })
    await waitFor(() =>
      expect(screen.getByRole('status')).toHaveTextContent(
        'Join the same priority tier'
      )
    )
    expect(source.isConnected).toBe(true)
    expect(source).toHaveStyle({ opacity: '0.2' })
    expect(
      document.querySelector(
        '[data-origin-x] [data-column-id="priority"] [data-slot="numeric-spinner-value"]'
      )
    ).toHaveTextContent('80')
    expect(
      document.querySelector('[data-sortable-id="channel:2"]')
    ).toHaveAttribute('data-priority-drop', 'same')
    fireEvent.keyDown(window, { key: 'Escape' })
    await waitFor(() =>
      expect(document.querySelector('[data-origin-x]')).not.toBeInTheDocument()
    )
    expect(
      document.querySelector('[data-priority-drop]')
    ).not.toBeInTheDocument()
    expect(source.style.opacity).toBe('')
    expect(source.style.transform).toBe('')
    expect(requests.filter((request) => !request.preview)).toEqual([])
  }
)

test.each(['table', 'card'] as const)(
  '%s distinguishes inserting a new tier from joining the target tier before release',
  async (view) => {
    await mount(view)
    pointerGeometry()
    const scope = screen.getByRole('region', { name: 'Channels' })
    const start =
      view === 'table'
        ? { clientX: 20, clientY: 250 }
        : { clientX: 660, clientY: 130 }
    const edge =
      view === 'table'
        ? { clientX: 20, clientY: 165 }
        : { clientX: 340, clientY: 150 }
    const center =
      view === 'table'
        ? { clientX: 20, clientY: 190 }
        : { clientX: 470, clientY: 150 }
    fireEvent.pointerDown(
      screen.getByRole('button', { name: 'Reorder channel 3' }),
      { pointerId: 1, button: 0, ...start }
    )
    fireEvent.pointerMove(scope, { pointerId: 1, ...edge })
    await screen.findByText('Release to insert a new priority tier')
    expect(document.querySelector('[data-priority-insertion]')).toBeVisible()
    expect(
      document.querySelector('[data-priority-drop="same"]')
    ).not.toBeInTheDocument()
    await screen.findByText('New priority: 90')
    fireEvent.pointerMove(scope, { pointerId: 1, ...center })
    await screen.findByText('Release to join priority 80')
    expect(
      screen.queryByText('Release to insert a new priority tier')
    ).not.toBeInTheDocument()
    expect(
      document.querySelector('[data-priority-insertion]')
    ).not.toBeVisible()
    expect(
      document.querySelector('[data-sortable-id="channel:2"]')
    ).toHaveAttribute('data-priority-drop', 'same')
    fireEvent.keyDown(window, { key: 'Escape' })
    await waitFor(() =>
      expect(
        screen.queryByText('Release to join priority 80')
      ).not.toBeInTheDocument()
    )
  }
)

test.each([
  { role: 1, write: false },
  { role: 10, write: false },
])(
  'role $role without channel-write permission cannot start priority changes',
  async ({ role, write }) => {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'limited',
      role,
      permissions: { admin_permissions: { channel: { write } } },
    })
    await mount('table', false)
    expect(await openDragModeItem(userEvent.setup())).toHaveAttribute(
      'aria-disabled',
      'true'
    )
    expect(
      screen.queryByRole('button', { name: 'Reorder channel 3' })
    ).not.toBeInTheDocument()
    expect(api.get).not.toHaveBeenCalledWith('/api/channel/priority/order')
    expect(requests).toEqual([])
  }
)

test('an admin explicitly granted channel-write permission can enter reorder mode without saving', async () => {
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'channel-editor',
    role: 10,
    permissions: { admin_permissions: { channel: { write: true } } },
  })
  await mount('table')
  expect(
    screen.getByRole('button', { name: 'Reorder channel 3' })
  ).toBeEnabled()
  expect(requests).toEqual([])
})
