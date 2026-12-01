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

import { localStudioStorage } from '../local-backend'
import {
  getStudioStorageMode,
  initStudioStorage,
  listStudioRecords,
  putStudioRecord,
  resetStudioMemoryStorage,
  resetStudioStorage,
} from '../studio-db'
import { installFakeStudioGateway } from './fake-gateway'

vi.mock('@/lib/api', () => ({
  api: { get: vi.fn(), put: vi.fn(), delete: vi.fn() },
}))

let gateway: ReturnType<typeof installFakeStudioGateway>

beforeEach(() => {
  resetStudioStorage()
  resetStudioMemoryStorage()
  gateway = installFakeStudioGateway()
})

describe('studio storage backend selection', () => {
  test('before any decision, data is kept in the browser', async () => {
    await putStudioRecord(1, 'canvases', 'c1', { id: 'c1' })

    expect(getStudioStorageMode()).toBe('local')
    expect(api.put).not.toHaveBeenCalled()
    expect(await localStudioStorage.listRecords(1, 'canvases')).toEqual([
      { id: 'c1' },
    ])
  })

  test('a gateway with storage enabled switches every call to the server', async () => {
    expect(await initStudioStorage()).toBe('remote')

    await putStudioRecord(1, 'canvases', 'c1', { id: 'c1' })

    expect(gateway.records.get('records/canvases/c1')).toEqual({ id: 'c1' })
    expect(await localStudioStorage.listRecords(1, 'canvases')).toEqual([])
    expect(await listStudioRecords(1, 'canvases')).toEqual([{ id: 'c1' }])
  })

  test('tasks and notifications follow the account like everything else', async () => {
    await initStudioStorage()

    await putStudioRecord(1, 'tasks', 't1', { id: 't1' })
    await putStudioRecord(1, 'notifications', 'n1', { id: 'n1' })

    expect(gateway.records.get('records/tasks/t1')).toEqual({ id: 't1' })
    expect(gateway.records.get('records/notifications/n1')).toEqual({
      id: 'n1',
    })
    expect(await localStudioStorage.listRecords(1, 'tasks')).toEqual([])
  })

  test('a gateway with storage disabled keeps the browser', async () => {
    gateway.enabled = false

    expect(await initStudioStorage()).toBe('local')

    await putStudioRecord(1, 'canvases', 'c1', { id: 'c1' })
    expect(api.put).not.toHaveBeenCalled()
  })

  test('a failing status request falls back to the browser', async () => {
    gateway.statusFails = true

    expect(await initStudioStorage()).toBe('local')
    expect(getStudioStorageMode()).toBe('local')
  })

  test('the gateway is asked only once per page load', async () => {
    await initStudioStorage()
    await initStudioStorage()

    expect(api.get).toHaveBeenCalledTimes(1)
    expect(api.get).toHaveBeenCalledWith(
      '/api/studio/storage/status',
      expect.objectContaining({ skipErrorHandler: true })
    )
  })
})
