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
import { type Query, useQuery } from '@tanstack/react-query'

import { isHttpUrl } from '@/lib/content-format'
import { getServerErrorStatus } from '@/lib/server-error-message'

import { type CanvasLinkConfig, getCanvasLinkConfig } from '../api'

// Explicit answers keep the entry hidden for the session; anything else
// (network, 5xx, 429) is asked again on the next mount or reconnect. The
// query cache is cleared whenever the login session changes.
const finalConfigStatuses = new Set([401, 403, 404])

function isTransientFailure(query: Query<CanvasLinkConfig>): boolean {
  return !finalConfigStatuses.has(getServerErrorStatus(query.state.error) ?? 0)
}

/** The canvas site address when the signed-in member may open it. */
export function useCanvasSiteUrl(signedIn: boolean): string | undefined {
  const config = useQuery({
    queryKey: ['canvas-link', 'config'],
    queryFn: getCanvasLinkConfig,
    enabled: signedIn,
    retry: false,
    retryOnMount: isTransientFailure,
    staleTime: Infinity,
    refetchOnReconnect: isTransientFailure,
    meta: { errorToast: false, redirectOnInternalServerError: false },
  })
  const data = config.data
  if (!data?.enabled || !data.allowed || !isHttpUrl(data.site_url)) {
    return undefined
  }
  return data.site_url
}
