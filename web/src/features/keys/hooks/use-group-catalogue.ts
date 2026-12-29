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
import { useQueries } from '@tanstack/react-query'
import { useMemo } from 'react'

import { requireServerSuccess } from '@/lib/server-error-message'

import { getApiKeyScopeModels } from '../api'
import type { GroupCatalogue } from '../lib/multi-group'

/** Models each of these groups offers the current customer. */
export function useGroupCatalogue(
  groups: readonly string[],
  userId: number | null
): {
  catalogue: GroupCatalogue
  loading: boolean
  failed: boolean
  retry: () => void
} {
  const queries = useQueries({
    queries: groups.map((group) => ({
      // Shares the single-group form's entry for the same group.
      queryKey: ['api-key-fixed-scope-models', userId, group, undefined],
      queryFn: async () =>
        requireServerSuccess(await getApiKeyScopeModels({ group })),
      staleTime: 0,
      refetchOnWindowFocus: false,
    })),
    combine: (results) => ({
      models: results.map((result) => result.data?.data),
      loading: results.some((result) => result.isPending),
      failed: results.some((result) => result.isError),
      retry: () => {
        for (const result of results) {
          if (result.isError) void result.refetch()
        }
      },
    }),
  })
  const { models } = queries
  const catalogue = useMemo(
    () =>
      new Map(
        groups.flatMap((group, index) => {
          const names = models[index]
          return names ? [[group, names] as const] : []
        })
      ),
    [groups, models]
  )
  return {
    catalogue,
    loading: queries.loading,
    failed: queries.failed,
    retry: queries.retry,
  }
}
