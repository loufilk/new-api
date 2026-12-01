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

import { localStudioStorage, resetStudioMemoryStorage } from '../local-backend'
import {
  resetStudioUploadNotice,
  uploadLocalStudioData,
} from '../upload-local-data'
import { installFakeStudioGateway } from './fake-gateway'

vi.mock('@/lib/api', () => ({
  api: { get: vi.fn(), put: vi.fn(), delete: vi.fn() },
}))
vi.mock('sonner', () => ({ toast: { info: vi.fn(), error: vi.fn() } }))

const OWNER = 7
let gateway: ReturnType<typeof installFakeStudioGateway>

function blobAsset(id: string) {
  return {
    id,
    name: id,
    source: { type: 'blob', blobKey: `asset:${id}`, mime: 'image/png' },
  }
}

async function keepLocally(id: string): Promise<void> {
  await localStudioStorage.putBlob(
    OWNER,
    `asset:${id}`,
    new Blob([id], { type: 'image/png' })
  )
  await localStudioStorage.putRecord(OWNER, 'assets', id, blobAsset(id))
}

beforeEach(() => {
  localStorage.clear()
  resetStudioMemoryStorage()
  resetStudioUploadNotice()
  gateway = installFakeStudioGateway()
})

describe('one-time upload of browser data', () => {
  test('an empty server collection receives the browser records and their blobs', async () => {
    await keepLocally('a1')
    await keepLocally('a2')

    expect(await uploadLocalStudioData(OWNER, 'assets')).toBe(2)

    expect(gateway.records.get('records/assets/a1')).toEqual(blobAsset('a1'))
    expect(gateway.records.get('records/assets/a2')).toEqual(blobAsset('a2'))
    expect(gateway.blobs.get('blobs/asset:a1')?.type).toBe('image/png')
    expect(gateway.blobs.get('blobs/asset:a2')?.size).toBe(2)
  })

  test('the browser copy is kept after the upload', async () => {
    await keepLocally('a1')

    await uploadLocalStudioData(OWNER, 'assets')

    expect(await localStudioStorage.listRecords(OWNER, 'assets')).toHaveLength(
      1
    )
    expect(await localStudioStorage.getBlob(OWNER, 'asset:a1')).not.toBeNull()
  })

  test('a server collection that already has records is left untouched', async () => {
    await localStudioStorage.putRecord(OWNER, 'canvases', 'c1', {
      id: 'c1',
      name: 'browser',
    })
    gateway.records.set('records/canvases/c9', { id: 'c9', name: 'server' })

    expect(await uploadLocalStudioData(OWNER, 'canvases')).toBe(0)

    expect(api.put).not.toHaveBeenCalled()
    expect([...gateway.records.keys()]).toEqual(['records/canvases/c9'])
  })

  test('an empty browser collection uploads nothing', async () => {
    expect(await uploadLocalStudioData(OWNER, 'tasks')).toBe(0)
    expect(api.put).not.toHaveBeenCalled()
  })

  test('running again after a finished upload sends nothing', async () => {
    await keepLocally('a1')
    await uploadLocalStudioData(OWNER, 'assets')
    vi.mocked(api.put).mockClear()

    expect(await uploadLocalStudioData(OWNER, 'assets')).toBe(0)
    expect(api.put).not.toHaveBeenCalled()
  })

  test('an interrupted upload continues with the records the server lacks', async () => {
    await keepLocally('a1')
    await keepLocally('a2')
    // The connection drops after the first asset is stored.
    const put = vi.mocked(api.put).getMockImplementation()
    let writes = 0
    vi.mocked(api.put).mockImplementation(async (...args) => {
      writes += 1
      if (writes > 2) throw new Error('Network Error')
      return put?.(...args)
    })
    await expect(uploadLocalStudioData(OWNER, 'assets')).rejects.toThrow()
    expect(gateway.records.size).toBe(1)

    gateway = Object.assign(installFakeStudioGateway(), {
      records: gateway.records,
      blobs: gateway.blobs,
    })
    const stored = [...gateway.records.keys()][0]
    gateway.records.set(stored, { id: stored.split('/')[2], name: 'edited' })

    expect(await uploadLocalStudioData(OWNER, 'assets')).toBe(1)
    expect(gateway.records.size).toBe(2)
    // The record that was already on the server is not overwritten.
    expect(gateway.records.get(stored)).toMatchObject({ name: 'edited' })
  })

  test('an asset the server refuses does not block the others', async () => {
    await keepLocally('a1')
    await keepLocally('a2')
    const put = vi.mocked(api.put).getMockImplementation()
    vi.mocked(api.put).mockImplementation(async (...args) => {
      if (args[0].endsWith('blobs/asset%3Aa1')) {
        throw Object.assign(new Error('too large'), {
          isAxiosError: true,
          response: { status: 413, data: {} },
        })
      }
      return put?.(...args)
    })

    expect(await uploadLocalStudioData(OWNER, 'assets')).toBe(1)
    expect([...gateway.records.keys()]).toEqual(['records/assets/a2'])
  })
})
