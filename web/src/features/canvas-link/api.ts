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
import { api, type ApiRequestConfig } from '@/lib/api'
import {
  getServerErrorSources,
  getServerErrorStatus,
  requireServerSuccess,
} from '@/lib/server-error-message'

export type CanvasLinkConfig = {
  enabled: boolean
  allowed: boolean
  site_url: string
}

export type CanvasLinkAuthorization = {
  redirect_to: string
}

type ApiResponse<T> = {
  success: boolean
  message?: string
  code?: string
  data: T
}

export type CanvasLinkFailure =
  | 'not_allowed'
  | 'disabled'
  | 'invalid_request'
  | 'rate_limited'
  | 'unknown'

// The routes authenticate with the refresh cookie only. A 401 cannot be fixed
// by refreshing the access token, and callers present failures themselves.
const browserSessionConfig: ApiRequestConfig = {
  skipAuthRefresh: true,
  skipErrorHandler: true,
}

export async function getCanvasLinkConfig(): Promise<CanvasLinkConfig> {
  const res = await api.get<ApiResponse<CanvasLinkConfig>>(
    '/api/user/auth/canvas-link/config',
    browserSessionConfig
  )
  return requireServerSuccess(res.data).data
}

export async function authorizeCanvasLink(params: {
  redirect_uri: string
  state: string
}): Promise<CanvasLinkAuthorization> {
  const res = await api.post<ApiResponse<CanvasLinkAuthorization>>(
    '/api/user/auth/canvas-link/authorize',
    params,
    browserSessionConfig
  )
  return requireServerSuccess(res.data).data
}

const failureByCode: Record<string, CanvasLinkFailure> = {
  CANVAS_LINK_NOT_ALLOWED: 'not_allowed',
  CANVAS_LINK_DISABLED: 'disabled',
  CANVAS_LINK_INVALID_REQUEST: 'invalid_request',
}

/** Map a failed canvas-link request to the explanation shown to the member. */
export function classifyCanvasLinkFailure(error: unknown): CanvasLinkFailure {
  for (const source of getServerErrorSources(error)) {
    if (typeof source.code === 'string' && failureByCode[source.code]) {
      return failureByCode[source.code]
    }
  }
  if (getServerErrorStatus(error) === 429) return 'rate_limited'
  return 'unknown'
}
