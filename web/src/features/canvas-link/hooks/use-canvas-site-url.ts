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
import { queryOptions, useQuery } from '@tanstack/react-query'

import { isHttpUrl } from '@/lib/content-format'

import { getCanvasLinkConfig } from '../api'

export const canvasLinkConfigKey = ['canvas-link', 'config'] as const

export function canvasLinkConfigOptions(userId?: number) {
  return queryOptions({
    queryKey: [...canvasLinkConfigKey, userId],
    queryFn: ({ signal }) => getCanvasLinkConfig(signal),
    enabled: Boolean(userId),
    retry: false,
    staleTime: 60_000,
    refetchOnWindowFocus: false,
    meta: { errorToast: false, redirectOnInternalServerError: false },
  })
}

/** The lightweight configuration is shared by the sidebar and consent page. */
export function useCanvasSiteUrl(userId?: number): string | undefined {
  const { data } = useQuery(canvasLinkConfigOptions(userId))
  if (!data?.enabled || !data.allowed || !isHttpUrl(data.site_url)) {
    return undefined
  }
  return data.site_url
}
