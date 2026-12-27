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
import { useMemo } from 'react'

import { useAuthStore } from '@/stores/auth-store'

import { getApiKeys } from '../api'

const ENABLED = 1
const MAX_KEYS = 100

/** Groups the signed-in user's enabled keys call, most used first. */
export function useMyKeyGroups(enabled = true) {
  const userId = useAuthStore((state) => state.auth.user?.id)
  const query = useQuery({
    queryKey: ['my-key-groups', userId],
    enabled: enabled && Boolean(userId),
    staleTime: 60_000,
    retry: false,
    meta: { errorToast: false, redirectOnInternalServerError: false },
    queryFn: async () => {
      const response = await getApiKeys({ p: 1, size: MAX_KEYS })
      return (response.data?.items ?? [])
        .filter((key) => (key.effective_status ?? key.status) === ENABLED)
        .map((key) => key.group?.trim() ?? '')
        .filter((group) => group && group !== 'auto')
    },
  })
  const groups = useMemo(() => {
    const counts = new Map<string, number>()
    for (const group of query.data ?? []) {
      counts.set(group, (counts.get(group) ?? 0) + 1)
    }
    return [...counts.entries()]
      .sort((a, b) => b[1] - a[1])
      .map(([group]) => group)
  }, [query.data])
  return { groups, isPending: query.isPending, isError: query.isError }
}
