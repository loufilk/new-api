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
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { SubscriptionsDialogs } from '../subscriptions-dialogs'
import { SubscriptionsPrimaryButtons } from '../subscriptions-primary-buttons'
import { SubscriptionsProvider } from '../subscriptions-provider'
import { SubscriptionsTable } from '../subscriptions-table'

const plansPath = '/api/subscription/admin/plans'
const catalogPath = '/api/option/waffo-pancake/subscription-product-options'
const client = new QueryClient({
  defaultOptions: { queries: { retry: false, gcTime: 0 } },
})

afterEach(() => {
  cleanup()
  client.clear()
  useAuthStore.getState().auth.reset()
})

async function renderManagement(
  role: number,
  confirmed: boolean | null = true
) {
  useAuthStore.getState().auth.setUser({ id: 7, username: 'fixture', role })
  const requests: string[] = []
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    requests.push(url)
    switch (url) {
      case '/api/user/topup/info':
        if (confirmed === null) throw new Error('Topup info unavailable')
        return {
          data: {
            success: true,
            data: {
              payment_compliance_confirmed: confirmed,
              payment_compliance_terms_version: 'v1',
            },
          },
        }
      case plansPath:
        return {
          data: {
            success: true,
            data: [
              {
                plan: {
                  id: 8,
                  title: 'Monthly',
                  price_amount: 2,
                  currency: 'USD',
                  duration_unit: 'month',
                  duration_value: 1,
                  enabled: true,
                  quota_reset_period: 'never',
                  total_amount: 0,
                  sort_order: 0,
                  allow_balance_pay: true,
                  allow_wallet_overflow: true,
                  max_purchase_per_user: 0,
                  waffo_pancake_product_id: 'PROD_8',
                },
              },
            ],
          },
        }
      case '/api/group':
        return { data: { success: true, data: ['default'] } }
      case catalogPath:
        return { data: { message: 'success', data: { products: [] } } }
      default:
        throw new Error(`Unexpected GET ${url}`)
    }
  })
  render(
    <QueryClientProvider client={client}>
      <SubscriptionsProvider>
        <SubscriptionsPrimaryButtons />
        <SubscriptionsTable />
        <SubscriptionsDialogs />
      </SubscriptionsProvider>
    </QueryClientProvider>
  )
  await screen.findByText('Monthly')
  await waitFor(() => expect(client.isFetching()).toBe(0))
  return requests
}

test('an admin can edit a plan without global options or losing its Pancake ID', async () => {
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const requests = await renderManagement(ROLE.ADMIN)
  expect(requests).not.toContainEqual(expect.stringMatching(/^\/api\/option/))
  const edit = screen.getByRole('button', { name: 'Edit' })
  await waitFor(() => expect(edit).toBeEnabled())
  fireEvent.click(edit)
  const title = await screen.findByLabelText('Plan Title')
  expect(requests).toContain('/api/group')
  expect(requests).not.toContain(catalogPath)
  expect(screen.queryByText('Waffo Pancake Product ID')).not.toBeInTheDocument()
  fireEvent.change(title, { target: { value: 'New title' } })
  fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(`${plansPath}/8`, {
      plan: expect.objectContaining({
        title: 'New title',
        waffo_pancake_product_id: 'PROD_8',
      }),
    })
  )
})

test('root keeps the Pancake catalog and product controls when creating a plan', async () => {
  const requests = await renderManagement(ROLE.SUPER_ADMIN)
  const create = screen.getByRole('button', { name: 'Create Plan' })
  await waitFor(() => expect(create).toBeEnabled())
  fireEvent.click(create)
  expect(await screen.findByText('Waffo Pancake Product ID')).toBeVisible()
  expect(requests).toContain(catalogPath)
  const product = screen.getByRole('button', { name: '+ Create' })
  expect(product).toBeDisabled()
  fireEvent.change(screen.getByLabelText('Plan Title'), {
    target: { value: 'Annual' },
  })
  fireEvent.change(screen.getByLabelText('Plan Price'), {
    target: { value: '24' },
  })
  expect(product).toBeEnabled()
})

test.each([false, null])(
  'plan list remains readable but mutations stay locked for compliance %s',
  async (confirmed) => {
    const requests = await renderManagement(ROLE.ADMIN, confirmed)
    expect(requests).toContain('/api/user/topup/info')
    expect(screen.getByRole('button', { name: 'Create Plan' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Edit' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Disable' })).toBeDisabled()
  }
)
