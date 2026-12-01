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
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { StudioAssetsPage } from '../../pages/assets'
import { resetStudioMemoryStorage } from '../../storage/studio-db'
import { useStudioAssetStore } from '../../stores/asset-store'
import { useStudioCanvasStore } from '../../stores/canvas-store'
import { useStudioPreferencesStore } from '../../stores/preferences-store'
import type { StudioAsset } from '../../types'

const router = vi.hoisted(() => ({
  search: {} as { tab?: string },
  navigate: vi.fn(),
}))

vi.mock('@tanstack/react-router', () => ({
  useSearch: () => router.search,
  useNavigate: () => router.navigate,
  Link: (props: { to: string; children?: ReactNode }) => (
    <a href={props.to}>{props.children}</a>
  ),
}))

vi.mock('../../hooks/use-studio-catalog', () => ({
  useStudioCatalog: () => ({ imageModels: [], videoModels: [] }),
}))

function work(patch: Partial<StudioAsset>): StudioAsset {
  return {
    id: 'sunset',
    kind: 'work',
    mediaType: 'image',
    name: 'Sunset',
    source: { type: 'url', url: 'https://example.com/sunset.png' },
    favorite: false,
    createdAt: 1_000,
    updatedAt: 1_000,
    ...patch,
  }
}

/** Follow the page's own navigation the way the router would. */
function followNavigation(view: ReturnType<typeof render>) {
  const options = router.navigate.mock.calls.at(-1)?.[0]
  router.search = options.search
  view.rerender(<StudioAssetsPage />)
}

beforeEach(() => {
  router.search = {}
  resetStudioMemoryStorage()
  useStudioAssetStore.setState({ ownerId: 1, hydrated: true, assets: [] })
  useStudioCanvasStore.setState({ ownerId: 1, hydrated: true, canvases: [] })
  useStudioPreferencesStore.setState({ ownerId: null, favoriteTemplates: [] })
})

describe('assets page', () => {
  test('a new user sees entries to create an image and a video under Works', () => {
    render(<StudioAssetsPage />)

    expect(
      screen.getByRole('link', { name: 'Create an image' })
    ).toHaveAttribute('href', '/studio/image')
    expect(
      screen.getByRole('link', { name: 'Create a video' })
    ).toHaveAttribute('href', '/studio/video')
  })

  test('a new user sees the upload entry under Materials', () => {
    router.search = { tab: 'materials' }
    render(<StudioAssetsPage />)

    expect(screen.getByText('No materials yet')).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Upload materials' })
    ).toBeInTheDocument()
  })

  test('uploading keeps media files as materials and rejects other files', async () => {
    router.search = { tab: 'materials' }
    render(<StudioAssetsPage />)
    const photo = new File(['x'], 'photo.png', { type: 'image/png' })
    const document = new File(['x'], 'notes.pdf', { type: 'application/pdf' })

    fireEvent.change(
      screen.getByLabelText('Upload materials', { selector: 'input' }),
      {
        target: { files: [photo, document] },
      }
    )

    expect(await screen.findByText('photo.png')).toBeInTheDocument()
    expect(useStudioAssetStore.getState().assets).toMatchObject([
      { kind: 'material', mediaType: 'image', name: 'photo.png' },
    ])
  })

  test('an item moved to the bin appears there and returns to Works when restored', () => {
    useStudioAssetStore.setState({ assets: [work({})] })
    const view = render(<StudioAssetsPage />)

    fireEvent.click(screen.getByRole('button', { name: 'Select' }))
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select all' }))
    fireEvent.click(screen.getByRole('button', { name: 'Move to recycle bin' }))

    expect(screen.queryByText('Sunset')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Recycle bin' }))
    followNavigation(view)

    expect(screen.getByText('Sunset')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Restore Sunset' }))

    expect(screen.getByText('The recycle bin is empty')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Back to assets' }))
    followNavigation(view)

    expect(screen.getByText('Sunset')).toBeInTheDocument()
  })

  test('permanent deletion waits for confirmation before removing the item', async () => {
    useStudioAssetStore.setState({ assets: [work({ deletedAt: 2_000 })] })
    router.search = { tab: 'trash' }
    render(<StudioAssetsPage />)

    fireEvent.click(
      screen.getByRole('button', { name: 'Delete Sunset permanently' })
    )

    const dialog = await screen.findByRole('alertdialog')
    expect(useStudioAssetStore.getState().assets).toHaveLength(1)

    fireEvent.click(
      within(dialog).getByRole('button', { name: 'Delete permanently' })
    )

    await waitFor(() =>
      expect(useStudioAssetStore.getState().assets).toHaveLength(0)
    )
    expect(screen.getByText('The recycle bin is empty')).toBeInTheDocument()
  })

  test('canceling the confirmation keeps the item in the bin', async () => {
    useStudioAssetStore.setState({ assets: [work({ deletedAt: 2_000 })] })
    router.search = { tab: 'trash' }
    render(<StudioAssetsPage />)

    fireEvent.click(
      screen.getByRole('button', { name: 'Delete Sunset permanently' })
    )
    const dialog = await screen.findByRole('alertdialog')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))

    expect(useStudioAssetStore.getState().assets).toHaveLength(1)
    expect(screen.getByText('Sunset')).toBeInTheDocument()
  })

  test('the bin says nothing about a retention period while the rule is undecided', () => {
    router.search = { tab: 'trash' }
    render(<StudioAssetsPage />)

    expect(screen.queryByText(/days/)).not.toBeInTheDocument()
  })

  test('Favorites lists a favorite template next to favorite assets', () => {
    useStudioAssetStore.setState({ assets: [work({ favorite: true })] })
    useStudioPreferencesStore.setState({
      favoriteTemplates: ['image-logo-minimal-mark'],
    })
    router.search = { tab: 'favorites' }
    render(<StudioAssetsPage />)

    expect(screen.getByText('Sunset')).toBeInTheDocument()
    expect(screen.getByText('Minimal symbol logo')).toBeInTheDocument()
  })
})
