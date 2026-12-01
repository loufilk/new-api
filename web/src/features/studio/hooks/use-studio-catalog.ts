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

import { loadStudioCatalog, type StudioModel } from '../lib/catalog'

const EMPTY: StudioModel[] = []

/** Image and video models the signed-in account can call. */
export function useStudioCatalog() {
  const userId = useAuthStore((state) => state.auth.user?.id ?? null)
  const group = useAuthStore((state) => String(state.auth.user?.group ?? ''))
  const query = useQuery({
    queryKey: ['studio-catalog', userId, group],
    queryFn: () => loadStudioCatalog(group),
    enabled: userId !== null,
    staleTime: 60_000,
  })
  const models = query.data?.models ?? EMPTY
  const imageModels = useMemo(
    () => models.filter((model) => model.kind === 'image'),
    [models]
  )
  const videoModels = useMemo(
    () => models.filter((model) => model.kind === 'video'),
    [models]
  )
  return {
    imageModels,
    videoModels,
    assistant: query.data?.assistant ?? null,
    isLoading: query.isLoading,
    isError: query.isError,
    refetch: query.refetch,
  }
}
