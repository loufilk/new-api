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
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import type { PlanRecord } from '../../types'
import { SubscriptionsMutateDrawer } from '../subscriptions-mutate-drawer'
import { SubscriptionsPrimaryButtons } from '../subscriptions-primary-buttons'
import {
  SubscriptionsProvider,
  useSubscriptions,
} from '../subscriptions-provider'

const originalAuth = useAuthStore.getState().auth
const info = '/api/user/topup/info'
const catalog = '/api/option/waffo-pancake/subscription-product-options'
const product = '/api/option/waffo-pancake/subscription-product'
const plan: PlanRecord = {
  plan: {
    id: 1,
    title: 'Alpha',
    price_amount: 5,
    currency: 'USD',
    duration_unit: 'month',
    duration_value: 1,
    quota_reset_period: 'never',
    enabled: true,
    sort_order: 0,
    allow_balance_pay: true,
    allow_wallet_overflow: true,
    max_purchase_per_user: 0,
    total_amount: 0,
    waffo_pancake_product_id: 'PROD_ORIGINAL',
  },
}
const other = {
  plan: {
    ...plan.plan,
    id: 2,
    title: 'Beta',
    waffo_pancake_product_id: 'PROD_B',
  },
}

const compliance = (value: unknown, version = 'v1') => ({
  success: true,
  data: {
    payment_compliance_confirmed: value,
    payment_compliance_terms_version: version,
  },
})

let client: QueryClient
let decision: unknown
const setRole = (role: number) =>
  useAuthStore.getState().auth.setUser({ id: 1, username: 'operator', role })

beforeEach(() => {
  client = new QueryClient()
  setRole(ROLE.ADMIN)
  useSystemConfigStore
    .getState()
    .setConfig({ currency: { ...DEFAULT_CURRENCY_CONFIG } })
  decision = compliance(true)
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === info) return { data: decision }
    if (url === '/api/group') return { data: { success: true, data: [] } }
    if (url === catalog)
      return { data: { message: 'success', data: { products: [] } } }
    throw new Error('Unexpected GET ' + url)
  })
  vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
  vi.spyOn(api, 'post').mockRejectedValue(new Error('Unexpected creation'))
})

afterEach(() => {
  cleanup()
  client.clear()
  useAuthStore.setState({ auth: originalAuth })
  vi.restoreAllMocks()
})

function Probe() {
  const { complianceStatus, retryCompliance } = useSubscriptions()
  return (
    <>
      <span>{complianceStatus}</span>
      <button type='button' onClick={retryCompliance}>
        Retry
      </button>
      <SubscriptionsPrimaryButtons />
    </>
  )
}
function view(row?: PlanRecord, open = true) {
  return (
    <QueryClientProvider client={client}>
      <SubscriptionsProvider>
        <Probe />
        {row && (
          <SubscriptionsMutateDrawer
            open={open}
            onOpenChange={vi.fn()}
            currentRow={row}
          />
        )}
      </SubscriptionsProvider>
    </QueryClientProvider>
  )
}

test.each([
  {
    label: 'valid negative',
    reply: compliance(false),
    expected: 'unconfirmed',
  },
  {
    label: 'unknown terms',
    reply: compliance(true, 'future'),
    expected: 'unavailable',
  },
  {
    label: 'invalid flag',
    reply: compliance('false'),
    expected: 'unavailable',
  },
  {
    label: 'failed request',
    reply: { success: false },
    expected: 'unavailable',
  },
])('locks plan changes on $label', async ({ reply, expected }) => {
  decision = reply
  render(view())
  expect(await screen.findByText(expected)).toBeVisible()
  expect(screen.getByRole('button', { name: 'Create Plan' })).toBeDisabled()
  expect(vi.mocked(api.get).mock.calls.map(([url]) => url)).toEqual([info])
})

test('loading and failed refetch do not reuse prior confirmation; retry recovers', async () => {
  render(view())
  expect(screen.getByText('loading')).toBeVisible()
  expect(await screen.findByText('confirmed')).toBeVisible()
  decision = undefined
  fireEvent.click(screen.getByText('Retry'))
  expect(await screen.findByText('unavailable')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Create Plan' })).toBeDisabled()
  decision = compliance(true)
  fireEvent.click(screen.getByText('Retry'))
  expect(await screen.findByText('confirmed')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Create Plan' })).toBeEnabled()
})

const save = () => screen.getByRole('button', { name: 'Save changes' })
const mint = () => screen.getByRole('button', { name: '+ Create' })
const expectSaved = async (row: PlanRecord, id?: string) => {
  fireEvent.click(save())
  await waitFor(() => expect(api.put).toHaveBeenCalledTimes(1))
  const [url, payload] = vi.mocked(api.put).mock.calls[0]
  expect(url).toBe('/api/subscription/admin/plans/' + row.plan.id)
  expect(payload).toHaveProperty('plan.title')
  if (id === undefined)
    expect(payload).not.toHaveProperty('plan.waffo_pancake_product_id')
  else expect(payload).toHaveProperty('plan.waffo_pancake_product_id', id)
}

test('Admin omits the binding and never fetches Root settings or product options', async () => {
  render(view(plan))
  await screen.findByText('confirmed')
  expect(await screen.findByDisplayValue('PROD_ORIGINAL')).toHaveAttribute(
    'readonly'
  )
  expect(
    screen.queryByRole('button', { name: '+ Create' })
  ).not.toBeInTheDocument()
  expect(
    vi.mocked(api.get).mock.calls.some(([url]) => url.startsWith('/api/option'))
  ).toBe(false)
  await expectSaved(plan)
  expect(api.post).not.toHaveBeenCalled()
})

function deferProduct() {
  let finish!: (id: string) => void
  const reply = new Promise<{
    data: { message: string; data: { product_id: string } }
  }>((resolve) => {
    finish = (id) =>
      resolve({ data: { message: 'success', data: { product_id: id } } })
  })
  vi.mocked(api.post).mockReturnValueOnce(reply)
  return (id: string) =>
    act(async () => {
      finish(id)
      await reply
    })
}

test('only the active Root draft owns the creation result and save lock', async () => {
  setRole(ROLE.SUPER_ADMIN)
  const first = deferProduct()
  const second = deferProduct()
  const { rerender } = render(view(plan))
  await screen.findByText('confirmed')
  fireEvent.click(mint())
  expect(api.post).toHaveBeenCalledWith(product, {
    name: 'Alpha',
    amount: '5.00',
  })
  expect(save()).toBeDisabled()
  const form = document.getElementById('subscription-form')
  if (!form) throw new Error('Expected an open plan form')
  fireEvent.submit(form)
  expect(api.put).not.toHaveBeenCalled()
  rerender(view(other))
  await screen.findByDisplayValue('Beta')
  fireEvent.click(mint())
  expect(api.post).toHaveBeenCalledTimes(2)
  await first('PROD_LATE')
  expect(save()).toBeDisabled()
  const dialog = screen.getByRole('dialog', { name: 'Update plan info' })
  const binding = within(dialog).getByPlaceholderText('Select a product')
  expect(binding).toHaveRole('combobox')
  expect(binding).toBeVisible()
  expect(binding).toHaveValue('PROD_B')
  await second('PROD_CURRENT')
  await expectSaved(other, 'PROD_CURRENT')
})

test('closing and reopening the same plan retires the original draft', async () => {
  setRole(ROLE.SUPER_ADMIN)
  const finish = deferProduct()
  const { rerender } = render(view(plan))
  await screen.findByText('confirmed')
  fireEvent.click(mint())
  rerender(view(plan, false))
  rerender(view(plan))
  await finish('PROD_LATE')
  await expectSaved(plan)
})

test('a product for old plan details cannot overwrite the edited binding', async () => {
  setRole(ROLE.SUPER_ADMIN)
  const finish = deferProduct()
  render(view(plan))
  await screen.findByText('confirmed')
  fireEvent.click(mint())
  fireEvent.change(screen.getByDisplayValue('Alpha'), {
    target: { value: 'Renamed' },
  })
  await finish('PROD_OLD_TITLE')
  await expectSaved(plan)
})

test('a role change while validation is pending retires the save', async () => {
  setRole(ROLE.SUPER_ADMIN)
  render(view(plan))
  await screen.findByText('confirmed')
  await act(async () => {
    fireEvent.click(save())
    setRole(ROLE.ADMIN)
  })
  await screen.findByDisplayValue('PROD_ORIGINAL')
  expect(api.put).not.toHaveBeenCalled()
})
