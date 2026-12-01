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
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { StudioStorageError } from '../errors'
import { fetchStudioStorageUsage, remoteStudioStorage } from '../remote-backend'
import { installFakeStudioGateway } from './fake-gateway'

vi.mock('@/lib/api', () => ({
  api: { get: vi.fn(), put: vi.fn(), delete: vi.fn() },
}))

const quiet = expect.objectContaining({ skipErrorHandler: true })
let gateway: ReturnType<typeof installFakeStudioGateway>

beforeEach(() => {
  gateway = installFakeStudioGateway()
})

describe('studio cloud storage requests', () => {
  test('listing a collection reads the items the gateway returns', async () => {
    gateway.records.set('records/tasks/t1', { id: 't1' })

    expect(await remoteStudioStorage.listRecords(7, 'tasks')).toEqual([
      { id: 't1' },
    ])
    expect(api.get).toHaveBeenCalledWith(
      '/api/studio/storage/records/tasks',
      quiet
    )
  })

  test('saving a record PUTs its JSON under the collection and id', async () => {
    await remoteStudioStorage.putRecord(7, 'preferences', 'studio', {
      welcomeSeen: true,
    })

    expect(api.put).toHaveBeenCalledWith(
      '/api/studio/storage/records/preferences/studio',
      { welcomeSeen: true },
      quiet
    )
  })

  test('deleting a record sends DELETE for that id', async () => {
    await remoteStudioStorage.deleteRecord(7, 'assets', 'a1')

    expect(api.delete).toHaveBeenCalledWith(
      '/api/studio/storage/records/assets/a1',
      quiet
    )
  })

  test('uploading a blob sends its bytes with its media type', async () => {
    const blob = new Blob(['png'], { type: 'image/png' })

    await remoteStudioStorage.putBlob(7, 'asset:a1', blob)

    expect(api.put).toHaveBeenCalledWith(
      '/api/studio/storage/blobs/asset%3Aa1',
      blob,
      expect.objectContaining({
        skipErrorHandler: true,
        headers: { 'Content-Type': 'image/png' },
      })
    )
  })

  test('downloading a blob asks for binary data', async () => {
    gateway.blobs.set(
      'blobs/asset:a1',
      new Blob(['png'], { type: 'image/png' })
    )

    const blob = await remoteStudioStorage.getBlob(7, 'asset:a1')

    expect(blob?.type).toBe('image/png')
    expect(api.get).toHaveBeenCalledWith(
      '/api/studio/storage/blobs/asset%3Aa1',
      expect.objectContaining({ skipErrorHandler: true, responseType: 'blob' })
    )
  })

  test('a blob the server does not have reads as missing', async () => {
    expect(await remoteStudioStorage.getBlob(7, 'asset:gone')).toBeNull()
  })

  test('deleting a blob sends DELETE for its key', async () => {
    await remoteStudioStorage.deleteBlob(7, 'asset:a1')

    expect(api.delete).toHaveBeenCalledWith(
      '/api/studio/storage/blobs/asset%3Aa1',
      quiet
    )
  })

  test('usage reads the bytes used and the limit', async () => {
    gateway.limit = 5000
    gateway.blobs.set('blobs/asset:a1', new Blob(['12345']))

    expect(await fetchStudioStorageUsage()).toEqual({ bytes: 5, limit: 5000 })
    expect(api.get).toHaveBeenCalledWith('/api/studio/storage/usage', quiet)
  })

  test('a 507 answer to an upload is reported as a full quota', async () => {
    gateway.full = true

    const failure = await remoteStudioStorage
      .putBlob(7, 'asset:a1', new Blob(['png'], { type: 'image/png' }))
      .catch((error: unknown) => error)

    expect(failure).toBeInstanceOf(StudioStorageError)
    expect((failure as StudioStorageError).code).toBe('quota_exceeded')
  })

  test('a dropped connection during a write is reported as unavailable', async () => {
    gateway.offline = true

    const failure = await remoteStudioStorage
      .putRecord(7, 'tasks', 't1', { id: 't1' })
      .catch((error: unknown) => error)

    expect((failure as StudioStorageError).code).toBe('unavailable')
  })
})
