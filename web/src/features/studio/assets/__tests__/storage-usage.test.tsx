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
import { fireEvent, render, screen } from '@testing-library/react'
import { toast } from 'sonner'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { installFakeStudioGateway } from '../../storage/__tests__/fake-gateway'
import { STUDIO_STORAGE_FULL } from '../../storage/errors'
import {
  initStudioStorage,
  resetStudioMemoryStorage,
  resetStudioStorage,
} from '../../storage/studio-db'
import { useStudioAssetStore } from '../../stores/asset-store'
import { MaterialUpload } from '../components/material-upload'
import { StorageUsage } from '../components/storage-usage'

vi.mock('@/lib/api', () => ({
  api: { get: vi.fn(), put: vi.fn(), delete: vi.fn() },
}))
vi.mock('sonner', () => ({
  toast: { info: vi.fn(), error: vi.fn(), success: vi.fn() },
}))

let gateway: ReturnType<typeof installFakeStudioGateway>

beforeEach(() => {
  resetStudioStorage()
  resetStudioMemoryStorage()
  gateway = installFakeStudioGateway()
  useStudioAssetStore.setState({ ownerId: 1, hydrated: true, assets: [] })
})

describe('cloud storage on the assets page', () => {
  test('with cloud storage the header shows used space against the limit', async () => {
    gateway.limit = 5_000_000_000
    gateway.blobs.set('blobs/asset:a1', new Blob(['x'.repeat(1500)]))
    await initStudioStorage()

    render(<StorageUsage />)

    expect(await screen.findByText('1.5 KB of 5 GB used')).toBeInTheDocument()
    expect(
      screen.getByRole('progressbar', { name: 'Cloud storage used' })
    ).toBeInTheDocument()
  })

  test('with browser storage no usage is shown', async () => {
    gateway.enabled = false
    await initStudioStorage()

    render(<StorageUsage />)

    expect(screen.queryByTestId('studio-storage-usage')).not.toBeInTheDocument()
  })

  test('uploading a material to a full storage tells the user why it failed', async () => {
    gateway.full = true
    await initStudioStorage()
    render(<MaterialUpload empty />)

    fireEvent.change(
      screen.getByLabelText('Upload materials', { selector: 'input' }),
      {
        target: {
          files: [new File(['x'], 'photo.png', { type: 'image/png' })],
        },
      }
    )

    await vi.waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith(STUDIO_STORAGE_FULL)
    )
    expect(toast.success).not.toHaveBeenCalled()
    expect(useStudioAssetStore.getState().assets).toEqual([])
  })
})
