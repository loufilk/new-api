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
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import '@/extensions/bootstrap'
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

type Params = Record<string, unknown>
/** Answers for single addresses. All other lists are empty. */
type Answers = Record<string, (params: Params) => unknown>

async function renderPanel(
  overview: Partial<AdminOverview>,
  role: number = ROLE.SUPER_ADMIN,
  answers: Answers = {}
) {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'operator', role })
  vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    const answer = answers[url]
    let data: unknown = { items: [], total: 0 }
    if (url.startsWith('/api/data/admin-overview')) {
      data = { ...quiet, ...overview }
    } else if (answer) {
      data = answer((config?.params ?? {}) as Params)
    }
    return { data: { success: true, data } }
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
  // Loading the extension directory is asynchronous even for empty queues.
  await act(async () => vi.dynamicImportSettled())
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
    '/system-info?tab=speed-billing',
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
    await screen.findByText('No open items. Billing status could not be read.')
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
  expect(screen.getByText(/¥/)).toHaveTextContent(/9,?988\.00.*1 order/)
  expect(screen.queryByText('3 orders')).not.toBeInTheDocument()
})

const ticket = (id: number, subject: string) => ({
  id,
  user_id: 1100 + id,
  subject,
  category: 'billing',
  status: 'processing',
  user_unread: false,
  admin_unread: true,
  last_message_at: 1_790_000_000,
  created_at: 1_790_000_000,
  updated_at: 1_790_000_000,
})
const open = async (name: string | RegExp) =>
  userEvent.click(await screen.findByRole('button', { name }))

it('opens the review of a waiting invoice without leaving the overview', async () => {
  await renderPanel({}, ROLE.SUPER_ADMIN, {
    '/api/admin/invoice/applications': (params) =>
      params.status === 'pending'
        ? {
            total: 7,
            items: [
              {
                id: 71,
                user_id: 1103,
                amount_minor: '120000',
                currency: 'CNY',
                created_at: 1_790_000_000,
                status: 'pending',
              },
            ],
          }
        : { total: 0, items: [] },
  })
  expect(screen.queryByText(/#71/)).not.toBeInTheDocument()
  await open('7 invoice applications are waiting for review')
  expect(screen.getByRole('link', { name: 'View all' })).toHaveAttribute(
    'href',
    '/invoice-management'
  )
  await open(/^Review: #71 · .*1,200\.00$/)
  // The first click must give feedback while the lazy review code loads.
  expect(await screen.findByRole('dialog')).toBeVisible()
  await act(async () => vi.dynamicImportSettled())
  await waitFor(() =>
    expect(api.get).toHaveBeenCalledWith(
      '/api/admin/invoice/applications/71',
      expect.anything()
    )
  )
})

it('counts new partner applications together with those being reviewed', async () => {
  const application = { site_name: 'Bluefin', created_at: 1_790_000_000 }
  await renderPanel({}, ROLE.SUPER_ADMIN, {
    '/api/admin/partner-applications': (params) =>
      params.status === 'submitted'
        ? { total: 2, items: [{ ...application, id: 5 }] }
        : { total: 1, items: [{ ...application, id: 4 }] },
  })
  await open('3 partner applications are waiting for review')
  expect(screen.getAllByRole('button', { name: /^Review: / })).toHaveLength(2)
})

it('shows applications only to administrators who may decide on them', async () => {
  await renderPanel({}, ROLE.ADMIN)
  expect(
    await screen.findByText('Nothing needs attention right now')
  ).toBeVisible()
  const urls = vi.mocked(api.get).mock.calls.map(([url]) => url)
  expect(urls).not.toContain('/api/admin/invoice/applications')
  expect(urls).not.toContain('/api/admin/partner-applications')
})

const withdrawals: Answers = {
  '/api/admin/support/tickets': (params) =>
    params.category === 'withdrawal' && params.status === 'processing'
      ? {
          total: 1,
          items: [{ ...ticket(12, 'Edited title'), category: 'withdrawal' }],
        }
      : { total: 0, items: [] },
}

it('lets the owner record the payout of a withdrawal request', async () => {
  const request = vi
    .spyOn(api, 'request')
    .mockResolvedValue({ data: { success: true, data: {} } })
  await renderPanel(
    { open_work: { withdrawals: 1, invoices: 0, partner_applications: 0 } },
    ROLE.SUPER_ADMIN,
    withdrawals
  )
  await open('1 withdrawal requests are waiting')
  expect(
    await screen.findByRole('link', { name: 'Reply: #12 · Edited title' })
  ).toHaveAttribute('href', '/support?ticket=12')
  await open(/^Record withdrawal: /)
  await act(async () => vi.dynamicImportSettled())
  const form = within(
    await screen.findByRole(
      'dialog',
      { name: 'Record withdrawal for user #1112' },
      { timeout: 5000 }
    )
  )
  expect(form.getByRole('textbox', { name: 'Support evidence' })).toHaveValue(
    'Ticket #12'
  )
  const user = userEvent.setup()
  await user.type(
    form.getByRole('textbox', { name: 'Referral reward ($)' }),
    '20'
  )
  await user.type(
    form.getByRole('textbox', { name: 'Payment-code profit ($)' }),
    '0'
  )
  await user.type(form.getByRole('textbox', { name: 'Reason' }), 'Paid out')
  expect(request).not.toHaveBeenCalled()
  await user.click(form.getByRole('checkbox'))
  await user.click(form.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(request).toHaveBeenCalledOnce())
  expect(request.mock.calls[0][0]).toMatchObject({
    url: '/api/agent-platform/simple/finance/withdrawal',
    data: {
      user_id: 1112,
      ticket_id: 12,
      manual_payment_confirmed: true,
      payment_quota: 0,
      evidence: 'Ticket #12',
    },
  })
})

it('leaves recording a payout to the owner', async () => {
  await renderPanel({ open_work: { withdrawals: 1 } }, ROLE.ADMIN, withdrawals)
  await open('1 withdrawal requests are waiting')
  expect(await screen.findByRole('link', { name: /^Reply: / })).toBeVisible()
  expect(
    screen.queryByRole('button', { name: /^Record withdrawal/ })
  ).not.toBeInTheDocument()
})

it('turns a channel that was disabled automatically on again', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: true } })
  const channel = { type: 1, other_info: '' }
  await renderPanel(
    { channels: { enabled: 3, manually_disabled: 1, auto_disabled: 1 } },
    ROLE.SUPER_ADMIN,
    {
      '/api/channel': () => ({
        total: 2,
        items: [
          { ...channel, id: 8, name: 'By hand', status: 2 },
          {
            ...channel,
            id: 9,
            name: 'Broken',
            status: 3,
            other_info: '{"status_reason":"HTTP 503"}',
          },
        ],
      }),
    }
  )
  await open('1 channels were disabled automatically')
  expect(await screen.findByText('#9 · Broken')).toBeVisible()
  expect(api.get).toHaveBeenCalledWith(
    '/api/channel',
    expect.objectContaining({
      params: expect.objectContaining({
        status: 'auto_disabled',
        page_size: 5,
      }),
    })
  )
  expect(screen.getByText('HTTP 503')).toBeVisible()
  expect(screen.queryByText(/By hand/)).not.toBeInTheDocument()
  await open('Enable: #9 · Broken')
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/channel/9/status',
      { status: 1 },
      expect.anything()
    )
  )
})

it('lists the accounts with the lowest balance', async () => {
  await renderPanel(
    { arrears: { users: 1, quota: -500000 } },
    ROLE.SUPER_ADMIN,
    {
      '/api/user/': (params) =>
        params.sort_by === 'quota' && params.sort_order === 'asc'
          ? {
              total: 2,
              items: [
                { id: 31, username: 'owes', quota: -500000 },
                { id: 32, username: 'fine', quota: 10 },
              ],
            }
          : { total: 0, items: [] },
    }
  )
  await open(/^1 accounts have a negative balance/)
  expect(await screen.findByText('#31 · owes')).toBeVisible()
  expect(screen.queryByText(/fine/)).not.toBeInTheDocument()
})

it('never says that all is done while something could not be checked', async () => {
  let offline = true
  await renderPanel({}, ROLE.SUPER_ADMIN, {
    '/api/admin/invoice/applications': () => {
      if (offline) throw new Error('offline')
      return { total: 0, items: [] }
    },
  })
  expect(
    await screen.findByText('Some open work could not be loaded.')
  ).toBeVisible()
  expect(
    screen.queryByText('Nothing needs attention right now')
  ).not.toBeInTheDocument()
  offline = false
  await open('Retry')
  expect(
    await screen.findByText('Nothing needs attention right now')
  ).toBeVisible()
})

it('uses overview counts without fetching private applications until a row is opened', async () => {
  await renderPanel(
    { open_work: { withdrawals: 1, invoices: 5, partner_applications: 3 } },
    ROLE.SUPER_ADMIN,
    withdrawals
  )
  expect(
    await screen.findByText('5 invoice applications are waiting for review')
  ).toBeVisible()
  expect(
    screen.getByText('3 partner applications are waiting for review')
  ).toBeVisible()
  expect(vi.mocked(api.get).mock.calls.map(([url]) => url)).not.toContain(
    '/api/admin/invoice/applications'
  )
  expect(vi.mocked(api.get).mock.calls.map(([url]) => url)).not.toContain(
    '/api/admin/partner-applications'
  )
  expect(vi.mocked(api.get).mock.calls.map(([url]) => url)).not.toContain(
    '/api/admin/support/tickets'
  )
  await open('1 withdrawal requests are waiting')
  expect(await screen.findByText('#12 · Edited title')).toBeVisible()
})
it('does not show a payout action for a tagged billing ticket returned by an old server', async () => {
  await renderPanel({ open_work: { withdrawals: 1 } }, ROLE.SUPER_ADMIN, {
    '/api/admin/support/tickets': () => ({
      total: 1,
      items: [ticket(12, 'Withdrawal request #withdrawal')],
    }),
  })
  await open('1 withdrawal requests are waiting')
  await screen.findByText('Nothing is waiting here any more.')
  expect(
    screen.queryByRole('button', { name: /^Record withdrawal/ })
  ).toBeNull()
})
it('does not report a clear queue for an unavailable count', async () => {
  await renderPanel({
    open_work: { withdrawals: null, invoices: 0, partner_applications: 0 },
  })
  expect(
    await screen.findByText('Some open work could not be loaded.')
  ).toBeVisible()
  expect(
    screen.queryByText('Nothing needs attention right now')
  ).not.toBeInTheDocument()
})

async function failNextRefresh(status: number) {
  vi.mocked(api.get).mockRejectedValue({
    isAxiosError: true,
    response: { status, data: {} },
  })
  await act(() =>
    client.refetchQueries({ queryKey: ['dashboard', 'admin-overview'] })
  )
}

it('keeps a form that is being filled in when a refresh fails', async () => {
  await renderPanel(
    { open_work: { withdrawals: 1 } },
    ROLE.SUPER_ADMIN,
    withdrawals
  )
  await open('1 withdrawal requests are waiting')
  await screen.findByText('#12 · Edited title')
  await open(/^Record withdrawal: /)
  await act(async () => vi.dynamicImportSettled())
  const reason = await screen.findByRole('textbox', { name: 'Reason' })
  await userEvent.type(reason, 'Paid out')

  await failNextRefresh(500)

  expect(
    await screen.findByText('Some open work could not be loaded.')
  ).toBeInTheDocument()
  expect(reason).toBeInTheDocument()
  expect(reason).toHaveValue('Paid out')
})

it('does not call an outdated list clear', async () => {
  await renderPanel({ open_work: { withdrawals: 0 } })
  expect(
    await screen.findByText('Nothing needs attention right now')
  ).toBeVisible()

  await failNextRefresh(500)

  expect(
    await screen.findByText('Some open work could not be loaded.')
  ).toBeVisible()
  expect(screen.getByRole('region', { name: 'Site today' })).toBeVisible()
  expect(
    screen.queryByText('Nothing needs attention right now')
  ).not.toBeInTheDocument()
})

it('hides the figures once the account may no longer read them', async () => {
  await renderPanel({ open_work: { withdrawals: 1 } })

  await failNextRefresh(403)

  expect(await screen.findByText('Failed to load site overview')).toBeVisible()
  expect(
    screen.queryByRole('region', { name: 'Site today' })
  ).not.toBeInTheDocument()
})
