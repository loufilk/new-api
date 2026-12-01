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
import { beforeEach, describe, expect, test } from 'vitest'

import {
  getStudioBlob,
  resetStudioMemoryStorage,
} from '../../storage/studio-db'
import { readStudioAssetFile, useStudioAssetStore } from '../asset-store'

function reset() {
  resetStudioMemoryStorage()
  useStudioAssetStore.setState({ ownerId: null, hydrated: false, assets: [] })
}

async function addImage(name: string) {
  return useStudioAssetStore.getState().addAsset({
    kind: 'work',
    mediaType: 'image',
    name,
    blob: new Blob(['png'], { type: 'image/png' }),
  })
}

describe('studio asset library', () => {
  beforeEach(reset)

  test('assets are stored per account and never shown to another account', async () => {
    await useStudioAssetStore.getState().hydrate(1)
    await addImage('sunrise')

    await useStudioAssetStore.getState().hydrate(2)
    expect(useStudioAssetStore.getState().assets).toEqual([])

    await useStudioAssetStore.getState().hydrate(1)
    expect(
      useStudioAssetStore.getState().assets.map((asset) => asset.name)
    ).toEqual(['sunrise'])
  })

  test('a trashed asset can be restored with its bytes intact', async () => {
    await useStudioAssetStore.getState().hydrate(1)
    const asset = await addImage('poster')

    useStudioAssetStore.getState().moveToTrash([asset.id])
    expect(useStudioAssetStore.getState().assets[0].deletedAt).toBeTypeOf(
      'number'
    )

    useStudioAssetStore.getState().restore([asset.id])
    const restored = useStudioAssetStore.getState().assets[0]
    expect(restored.deletedAt).toBeUndefined()
    expect((await readStudioAssetFile(restored))?.type).toBe('image/png')
  })

  test('permanent deletion removes the record and its blob', async () => {
    await useStudioAssetStore.getState().hydrate(1)
    const asset = await addImage('draft')
    const blobKey = asset.source.type === 'blob' ? asset.source.blobKey : ''

    await useStudioAssetStore.getState().deleteForever([asset.id])

    expect(useStudioAssetStore.getState().assets).toEqual([])
    expect(await getStudioBlob(1, blobKey)).toBeNull()
    useStudioAssetStore.setState({ hydrated: false })
    await useStudioAssetStore.getState().hydrate(1)
    expect(useStudioAssetStore.getState().assets).toEqual([])
  })

  test('renaming to blank text keeps the old name', async () => {
    await useStudioAssetStore.getState().hydrate(1)
    const asset = await addImage('logo')

    useStudioAssetStore.getState().renameAsset(asset.id, '   ')
    expect(useStudioAssetStore.getState().assets[0].name).toBe('logo')

    useStudioAssetStore.getState().renameAsset(asset.id, ' brand mark ')
    expect(useStudioAssetStore.getState().assets[0].name).toBe('brand mark')
  })
})
