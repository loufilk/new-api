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
  defaultParseSearch,
  defaultStringifySearch,
} from '@tanstack/react-router'

const authorizationParams = ['redirect_uri', 'state'] as const

// The router normally treats search values as JSON. Canvas authorization
// values must stay opaque before the authenticated guard builds a sign-in
// return URL, including numbers too large for JavaScript and repeated keys.
export function parseCanvasLinkSearch(search: string): Record<string, unknown> {
  const result: Record<string, unknown> = defaultParseSearch(search)
  if (result.redirect_uri === undefined) return result
  const params = new URLSearchParams(search)
  for (const key of authorizationParams) {
    const values = params.getAll(key)
    if (values.length > 0) {
      result[key] = values.length === 1 ? values[0] : values
    }
  }
  return result
}

export function stringifyCanvasLinkSearch(
  search: Record<string, unknown>
): string {
  const serialized = defaultStringifySearch(search)
  if (search.redirect_uri === undefined) return serialized
  const params = new URLSearchParams(serialized)
  for (const key of authorizationParams) {
    params.delete(key)
    const value = search[key]
    if (typeof value === 'string') params.set(key, value)
    else if (Array.isArray(value)) {
      for (const item of value) {
        if (typeof item === 'string') params.append(key, item)
      }
    }
  }
  const result = params.toString()
  return result ? `?${result}` : ''
}
