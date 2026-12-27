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
import { useQuery } from '@tanstack/react-query'

import { getSimpleAgentBalance } from '@/features/agent-platform/simple-api'
import { useAuthSessionEpoch } from '@/hooks/use-auth-session-epoch'
import { getSelf } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type { UserWalletData } from '../types'

/** The signed-in user and, for an agent, the balance rewards can move to. */
export function useReferralAccount() {
  const epoch = useAuthSessionEpoch()
  const user = useQuery({
    queryKey: ['wallet', 'user', epoch],
    gcTime: 0,
    meta: { redirectOnInternalServerError: false },
    queryFn: async () =>
      requireServerSuccess(await getSelf()).data as UserWalletData,
  })
  const isAgent = !!user.data?.agent_profile && (user.data?.role ?? 1) < 10
  const balance = useQuery({
    queryKey: [
      'agent-platform',
      user.data?.id,
      'simple-balance',
      epoch,
      isAgent,
    ],
    gcTime: 0,
    meta: { redirectOnInternalServerError: false },
    queryFn: ({ signal }) => getSimpleAgentBalance(signal),
    enabled: isAgent,
  })
  return { user, isAgent, balance }
}
