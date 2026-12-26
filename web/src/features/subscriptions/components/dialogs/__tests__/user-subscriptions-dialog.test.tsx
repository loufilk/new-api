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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { UserSubscriptionsDialog } from '../user-subscriptions-dialog'

test('adding a plan reloads the list and closing clears the chosen plan', async () => {
  const user = userEvent.setup()
  const plan = { plan: { id: 3, title: 'Monthly', price_amount: 9 } }
  const record = {
    subscription: {
      id: 11,
      plan_id: 3,
      status: 'active',
      start_time: 1,
      end_time: 4_102_444_800,
      amount_total: 0,
    },
  }
  const owned: unknown[] = []
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: url.includes('/users/') ? [...owned] : [plan],
    },
  }))
  const post = vi.spyOn(api, 'post').mockImplementation(async () => {
    owned.push(record)
    return { data: { success: true, data: {} } }
  })
  const onOpenChange = vi.fn()
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <UserSubscriptionsDialog
        open
        onOpenChange={onOpenChange}
        user={{ id: 7, username: 'alice' }}
      />
    </QueryClientProvider>
  )

  expect(await screen.findByText('No subscription records')).toBeVisible()
  const add = screen.getByRole('button', { name: 'Add subscription' })
  expect(add).toBeDisabled()
  await user.click(screen.getByRole('combobox'))
  await user.click(await screen.findByRole('option', { name: /Monthly/ }))
  await user.click(add)

  expect(await screen.findByText('Monthly')).toBeVisible()
  expect(screen.queryByText('No subscription records')).not.toBeInTheDocument()
  expect(post).toHaveBeenCalledTimes(1)
  await user.click(screen.getByRole('button', { name: 'Close' }))
  expect(onOpenChange).toHaveBeenCalledWith(false)
  expect(screen.getByRole('combobox')).toHaveValue('')
  client.clear()
})
