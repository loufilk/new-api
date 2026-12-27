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
import { act, renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { useReferralAccount } from '../hooks/use-referral-account'
import { useWalletSummary, useReferralRewards } from '../hooks/use-wallet'

it('does not show cached balances, personal info or rewards from a previous account', async () => {
  const initial = useAuthStore.getState().auth
  const client = new QueryClient({
    defaultOptions: { queries: { staleTime: 60_000, retry: false } },
  })
  const set = (id: number) =>
    initial.setUser({ id, role: 1, username: `fixture-${id}` })
  set(7)
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    const owner = useAuthStore.getState().auth.user?.id
    if (url === '/api/user/self') {
      return { data: { success: true, data: { id: owner, role: 1 } } }
    }
    if (url === '/api/user/wallet') {
      return {
        data: { success: true, data: { total: owner === 7 ? 111 : 222 } },
      }
    }
    if (url.startsWith('/api/user/referral/rewards')) {
      return {
        data: {
          success: true,
          data: { total: owner === 7 ? 11 : 22, items: [] },
        },
      }
    }
    throw new Error('Unexpected fixture request')
  })
  const view = renderHook(
    () => ({
      wallet: useWalletSummary(),
      rewards: useReferralRewards(1, 20),
      account: useReferralAccount(),
    }),
    {
      wrapper: ({ children }: { children: ReactNode }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ),
    }
  )
  try {
    await waitFor(() =>
      expect(view.result.current.wallet.summary?.total).toBe(111)
    )
    await waitFor(() => expect(view.result.current.rewards.total).toBe(11))
    expect(view.result.current.account.user.data?.id).toBe(7)
    act(() => set(8))
    expect(view.result.current.wallet.summary?.total).not.toBe(111)
    expect(view.result.current.account.user.data?.id).not.toBe(7)
    expect(view.result.current.rewards.total).not.toBe(11)
    await waitFor(() =>
      expect(view.result.current.wallet.summary?.total).toBe(222)
    )
    await waitFor(() => expect(view.result.current.rewards.total).toBe(22))
    expect(view.result.current.account.user.data?.id).toBe(8)
  } finally {
    view.unmount()
    get.mockRestore()
    client.clear()
    initial.setUser(initial.user)
  }
})
