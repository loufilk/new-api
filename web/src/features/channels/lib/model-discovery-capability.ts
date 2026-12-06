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
import { MODEL_FETCHABLE_TYPES } from '../constants'

type BuiltinModelDiscoveryChannel = {
  type: number
  base_url?: string | null
}

/** Mirrors the existing built-in discovery route, not inference capability. */
export function isBuiltinChannelModelFetchable(
  channel: BuiltinModelDiscoveryChannel
): boolean {
  if (!MODEL_FETCHABLE_TYPES.has(channel.type)) return false
  if (channel.type !== 45) return true
  const baseUrl = channel.base_url?.trim() ?? ''
  if (!baseUrl) return true
  // The backend maps this inference-only alias to /api/coding/v3 and then
  // appends /v1/models. There is no verified discovery route for that plan.
  if (baseUrl === 'doubao-coding-plan') return false
  try {
    const url = new URL(baseUrl)
    return (
      (url.protocol === 'https:' || url.protocol === 'http:') &&
      !/\/api\/coding(?:\/|$)/i.test(decodeURIComponent(url.pathname))
    )
  } catch {
    return false
  }
}
