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
import { vi } from 'vitest'

import { api } from '@/lib/api'

function httpError(status: number, code: string): Error {
  return Object.assign(new Error(`Request failed with status code ${status}`), {
    isAxiosError: true,
    response: { status, data: { error: { code, message: code } } },
  })
}

/**
 * In-memory stand-in for the gateway's `/api/studio/storage` routes, wired
 * into the mocked `api` instance. The test file must mock `@/lib/api` with
 * `get`, `put` and `delete` spies.
 */
export function installFakeStudioGateway() {
  const gateway = {
    enabled: true,
    /** The status request itself fails. */
    statusFails: false,
    /** Every record and blob request fails like a dropped connection. */
    offline: false,
    /** Blob uploads answer 507 quota_exceeded. */
    full: false,
    limit: 1000,
    records: new Map<string, unknown>(),
    blobs: new Map<string, Blob>(),
  }
  const base = '/api/studio/storage/'

  const guard = () => {
    if (gateway.offline) throw new Error('Network Error')
  }

  vi.mocked(api.get).mockImplementation(async (url: string) => {
    const path = url.slice(base.length)
    if (path === 'status') {
      if (gateway.statusFails) throw new Error('Network Error')
      return { data: { success: true, data: { enabled: gateway.enabled } } }
    }
    guard()
    if (path === 'usage') {
      let bytes = 0
      for (const blob of gateway.blobs.values()) bytes += blob.size
      return { data: { bytes, limit: gateway.limit } }
    }
    if (path.startsWith('records/')) {
      const prefix = `${path}/`
      const items = [...gateway.records.entries()]
        .filter(([key]) => key.startsWith(prefix))
        .map(([, value]) => value)
      return { data: { items } }
    }
    const blob = gateway.blobs.get(decodeURIComponent(path))
    if (!blob) throw httpError(404, 'not_found')
    return { data: blob }
  })

  vi.mocked(api.put).mockImplementation(
    async (url: string, body?: unknown, config?: { headers?: unknown }) => {
      guard()
      const path = decodeURIComponent(url.slice(base.length))
      if (path.startsWith('blobs/')) {
        if (gateway.full) throw httpError(507, 'quota_exceeded')
        const headers = config?.headers as Record<string, string> | undefined
        gateway.blobs.set(
          path,
          new Blob([body as Blob], { type: headers?.['Content-Type'] })
        )
      } else {
        gateway.records.set(path, structuredClone(body))
      }
      return { data: undefined }
    }
  )

  vi.mocked(api.delete).mockImplementation(async (url: string) => {
    guard()
    const path = decodeURIComponent(url.slice(base.length))
    gateway.records.delete(path)
    gateway.blobs.delete(path)
    return { data: undefined }
  })

  return gateway
}
