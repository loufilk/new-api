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
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterContextProvider,
} from '@tanstack/react-router'
import { render as renderBare, screen } from '@testing-library/react'
import type { ReactElement } from 'react'
import { describe, expect, test } from 'vitest'

import type { UserWalletData, WalletSummary } from '../../types'
import { WalletStatsCard } from '../wallet-stats-card'

const user: UserWalletData = {
  id: 7,
  username: 'wallet-user',
  quota: 9_999_999,
  used_quota: 1_500_000,
  request_count: 12_345,
  aff_count: 0,
  group: 'default',
}

const summary: WalletSummary = {
  referral_available_quota: 1_000_000,
  referral_total_quota: 3_000_000,
  referral_invite_count: 2,
  total: 2_000_000,
  paid: 1_000_000,
  bonus: 500_000,
  reward: 500_000,
  rules: {
    signup_bonus_enabled: true,
    signup_bonus_quota: 500_000,
    referral_bonus_enabled: true,
    referral_bonus_rate: 0.05,
  },
}

const router = createRouter({
  routeTree: createRootRoute(),
  history: createMemoryHistory({ initialEntries: ['/wallet'] }),
})
const render = (card: ReactElement) =>
  renderBare(card, {
    wrapper: (props) => (
      <RouterContextProvider router={router}>
        {props.children}
      </RouterContextProvider>
    ),
  })

function getStat(container: HTMLElement, key: string): HTMLElement {
  const stat = container.querySelector<HTMLElement>(
    `[data-wallet-stat="${key}"]`
  )
  expect(stat).not.toBeNull()
  return stat as HTMLElement
}

describe('wallet stats card', () => {
  test('shows a granted agent test credit inside bonus balance without treating it as withdrawable income', () => {
    render(
      <WalletStatsCard
        user={user}
        summary={{
          ...summary,
          agent_test_bonus: { quota: 1_500_000, status: 'granted' },
        }}
      />
    )
    expect(
      screen.getByText(
        'Your $3 agent invitation test credit was added to bonus balance and follows its model restrictions.'
      )
    ).toBeVisible()
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })
  test('explains why the invitation test credit was not granted', () => {
    render(
      <WalletStatsCard
        user={user}
        summary={{
          ...summary,
          agent_test_bonus: { quota: 0, status: 'payment_compliance_required' },
        }}
      />
    )
    expect(screen.getByRole('status')).toHaveTextContent(
      'Agent invitation test credit was not granted because payment compliance was not confirmed at registration. Contact support for details.'
    )
  })
  test('shows one balance and how much of it is bonus credit', () => {
    const { container } = render(
      <WalletStatsCard user={user} summary={summary} />
    )
    const balance = getStat(container, 'balance')
    expect(balance).toHaveTextContent('Available balance$4.00')
    expect(balance).toHaveTextContent('Includes $2.00 of bonus credit')
    expect(balance).toHaveTextContent(
      'Signup bonus applies to eligible models; invitation rewards apply to all models'
    )
    expect(getStat(container, 'usage')).toHaveTextContent('Total Usage$3.00')
    expect(getStat(container, 'requests')).toHaveTextContent(
      'API Requests12,345'
    )
    expect(container).not.toHaveTextContent('Paid Balance')
  })

  test('does not mention bonus credit when there is none, and never rounds the balance', () => {
    const { container } = render(
      <WalletStatsCard
        user={user}
        summary={{
          ...summary,
          total: 6_172_839_000,
          paid: 6_172_839_000,
          bonus: 0,
          reward: 0,
        }}
      />
    )
    expect(getStat(container, 'balance')).toHaveTextContent(
      /^Available balance\$12,?345\.68$/
    )
  })

  test('loads balance and user metrics independently', () => {
    const { container, rerender } = render(
      <WalletStatsCard user={user} summary={summary} summaryLoading />
    )
    const skeletons = (key: string) =>
      getStat(container, key).querySelectorAll('[data-slot="skeleton"]')
    expect(skeletons('balance')).toHaveLength(2)
    expect(getStat(container, 'balance')).not.toHaveTextContent('$')
    expect(getStat(container, 'usage')).toHaveTextContent('$3.00')

    rerender(<WalletStatsCard user={user} summary={summary} userLoading />)
    expect(getStat(container, 'balance')).toHaveTextContent('$4.00')
    expect(skeletons('usage')).toHaveLength(1)
    expect(skeletons('requests')).toHaveLength(1)
  })
})
