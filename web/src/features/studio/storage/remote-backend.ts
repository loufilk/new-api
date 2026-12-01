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
import axios from 'axios'

import { api } from '@/lib/api'

import { StudioStorageError, type StudioStorageErrorCode } from './errors'
import type {
  StudioCollection,
  StudioStorageBackend,
  StudioStorageUsage,
} from './types'

/**
 * Account-side persistence for the studio: the gateway authenticates the
 * dashboard session and forwards to the storage service, so `ownerId` is not
 * sent — the server always uses the signed-in account.
 */
const BASE = '/api/studio/storage'
const REQUEST = { skipErrorHandler: true } as const

function recordsPath(collection: StudioCollection, id?: string): string {
  const path = `${BASE}/records/${collection}`
  return id === undefined ? path : `${path}/${encodeURIComponent(id)}`
}

function blobPath(key: string): string {
  return `${BASE}/blobs/${encodeURIComponent(key)}`
}

function writeError(error: unknown): StudioStorageError {
  if (error instanceof StudioStorageError) return error
  const response = axios.isAxiosError(error) ? error.response : undefined
  const body = response?.data as { error?: { code?: unknown } } | undefined
  let code: StudioStorageErrorCode = 'unavailable'
  if (response?.status === 507 || body?.error?.code === 'quota_exceeded') {
    code = 'quota_exceeded'
  } else if (response?.status === 413 || response?.status === 415) {
    code = 'rejected'
  }
  return new StudioStorageError(code)
}

/** Whether the gateway has cloud storage configured. */
export async function fetchStudioStorageEnabled(): Promise<boolean> {
  const response = await api.get(`${BASE}/status`, {
    ...REQUEST,
    disableDuplicate: true,
  })
  return response.data?.data?.enabled === true
}

export async function fetchStudioStorageUsage(): Promise<StudioStorageUsage | null> {
  const response = await api.get(`${BASE}/usage`, {
    ...REQUEST,
    disableDuplicate: true,
  })
  const usage = response.data as Partial<StudioStorageUsage> | undefined
  if (typeof usage?.bytes !== 'number' || typeof usage.limit !== 'number') {
    return null
  }
  return { bytes: usage.bytes, limit: usage.limit }
}

export const remoteStudioStorage: StudioStorageBackend = {
  listRecords: async <T>(_ownerId: number, collection: StudioCollection) => {
    const response = await api.get(recordsPath(collection), {
      ...REQUEST,
      disableDuplicate: true,
    })
    const items: unknown = response.data?.items
    return Array.isArray(items) ? (items as T[]) : []
  },

  putRecord: async (_ownerId, collection, id, value) => {
    try {
      await api.put(recordsPath(collection, id), value, REQUEST)
    } catch (error) {
      throw writeError(error)
    }
  },

  deleteRecord: async (_ownerId, collection, id) => {
    try {
      await api.delete(recordsPath(collection, id), REQUEST)
    } catch (error) {
      throw writeError(error)
    }
  },

  putBlob: async (_ownerId, key, blob) => {
    try {
      await api.put(blobPath(key), blob, {
        ...REQUEST,
        headers: { 'Content-Type': blob.type || 'application/octet-stream' },
      })
    } catch (error) {
      throw writeError(error)
    }
  },

  getBlob: async (_ownerId, key) => {
    try {
      const response = await api.get(blobPath(key), {
        ...REQUEST,
        responseType: 'blob',
      })
      return response.data instanceof Blob ? response.data : null
    } catch {
      // Missing or unreachable: the asset is shown as unavailable.
      return null
    }
  },

  deleteBlob: async (_ownerId, key) => {
    try {
      await api.delete(blobPath(key), REQUEST)
    } catch (error) {
      throw writeError(error)
    }
  },
}
