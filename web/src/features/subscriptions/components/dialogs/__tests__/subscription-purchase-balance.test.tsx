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
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { formatQuota } from '@/lib/format'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import type { PlanRecord } from '../../../types'
import { SubscriptionPurchaseDialog } from '../subscription-purchase-dialog'

const clients: QueryClient[] = []
const plan: PlanRecord = {
  plan: {
    id: 1,
    title: 'Basic',
    price_amount: 1,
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
  },
}

beforeEach(() => {
  useSystemConfigStore
    .getState()
    .setConfig({ currency: { ...DEFAULT_CURRENCY_CONFIG } })
})
afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
})

function renderPurchase(userQuota: number) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  })
  clients.push(client)
  return render(
    <QueryClientProvider client={client}>
      <SubscriptionPurchaseDialog
        open
        onOpenChange={vi.fn()}
        plan={plan}
        userQuota={userQuota}
      />
    </QueryClientProvider>
  )
}

test('shows signed wallet debt while keeping balance redemption disabled', async () => {
  const post = vi.spyOn(api, 'post')
  renderPurchase(-500000)
  expect(await screen.findByText(formatQuota(-500000))).toBeVisible()
  expect(screen.getByText('Insufficient balance')).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Pay with Balance' })
  ).toBeDisabled()
  expect(post).not.toHaveBeenCalled()
})

test('invalid wallet data displays zero and cannot authorize a paid subscription', async () => {
  renderPurchase(Number.NaN)
  expect(await screen.findByText(formatQuota(0))).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Pay with Balance' })
  ).toBeDisabled()
})

test('an exact positive balance remains eligible for balance redemption', async () => {
  renderPurchase(500000)
  expect(
    await screen.findByRole('button', { name: 'Pay with Balance' })
  ).toBeEnabled()
  expect(screen.queryByText('Insufficient balance')).not.toBeInTheDocument()
})
