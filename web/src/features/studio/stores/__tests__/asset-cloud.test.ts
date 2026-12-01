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

import { installFakeStudioGateway } from '../../storage/__tests__/fake-gateway'
import { STUDIO_STORAGE_FULL } from '../../storage/errors'
import {
  initStudioStorage,
  resetStudioMemoryStorage,
  resetStudioStorage,
  useStudioStorageStore,
} from '../../storage/studio-db'
import { useStudioAssetStore } from '../asset-store'

vi.mock('@/lib/api', () => ({
  api: { get: vi.fn(), put: vi.fn(), delete: vi.fn() },
}))
vi.mock('sonner', () => ({ toast: { info: vi.fn(), error: vi.fn() } }))

let gateway: ReturnType<typeof installFakeStudioGateway>

function addImage(name: string) {
  return useStudioAssetStore.getState().addAsset({
    kind: 'material',
    mediaType: 'image',
    name,
    blob: new Blob(['12345'], { type: 'image/png' }),
  })
}

beforeEach(async () => {
  resetStudioStorage()
  resetStudioMemoryStorage()
  gateway = installFakeStudioGateway()
  await initStudioStorage()
  useStudioAssetStore.setState({ ownerId: null, hydrated: false, assets: [] })
  await useStudioAssetStore.getState().hydrate(1)
})

describe('studio assets in cloud storage', () => {
  test('an added asset is stored on the server and read back on another device', async () => {
    const asset = await addImage('poster')
    await vi.waitFor(() =>
      expect(gateway.records.has(`records/assets/${asset.id}`)).toBe(true)
    )

    useStudioAssetStore.setState({ ownerId: null, hydrated: false, assets: [] })
    await useStudioAssetStore.getState().hydrate(1)

    expect(
      useStudioAssetStore.getState().assets.map((item) => item.name)
    ).toEqual(['poster'])
    expect(gateway.blobs.get(`blobs/asset:${asset.id}`)?.type).toBe('image/png')
  })

  test('a full quota rejects the upload with a clear reason and adds nothing', async () => {
    gateway.full = true

    await expect(addImage('poster')).rejects.toThrow(STUDIO_STORAGE_FULL)

    expect(useStudioAssetStore.getState().assets).toEqual([])
    expect(gateway.records.size).toBe(0)
  })

  test('the usage meter follows uploads and permanent deletions', async () => {
    const asset = await addImage('poster')
    await vi.waitFor(() =>
      expect(useStudioStorageStore.getState().usage).toEqual({
        bytes: 5,
        limit: 1000,
      })
    )

    await useStudioAssetStore.getState().deleteForever([asset.id])

    await vi.waitFor(() =>
      expect(useStudioStorageStore.getState().usage?.bytes).toBe(0)
    )
    expect(gateway.records.size).toBe(0)
    expect(gateway.blobs.size).toBe(0)
  })
})
