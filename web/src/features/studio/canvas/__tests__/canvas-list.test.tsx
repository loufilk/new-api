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
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { StudioCanvasListPage } from '../../pages/canvas-list'
import { resetStudioMemoryStorage } from '../../storage/studio-db'
import { useStudioAssetStore } from '../../stores/asset-store'
import { useStudioCanvasStore } from '../../stores/canvas-store'

const mocks = vi.hoisted(() => ({ navigate: vi.fn() }))

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => mocks.navigate,
}))

function seed(name: string) {
  return useStudioCanvasStore.getState().createCanvas({ name })
}

describe('StudioCanvasListPage', () => {
  beforeEach(() => {
    resetStudioMemoryStorage()
    mocks.navigate.mockReset()
    useStudioAssetStore.setState({ ownerId: 1, hydrated: true, assets: [] })
    useStudioCanvasStore.setState({ ownerId: 1, hydrated: true, canvases: [] })
  })

  it('creates a canvas and opens it when New blank canvas is clicked', async () => {
    render(<StudioCanvasListPage />)

    const buttons = screen.getAllByRole('button', { name: 'New blank canvas' })
    await userEvent.click(buttons[0])

    const [canvas] = useStudioCanvasStore.getState().canvases
    expect(canvas.name).toBe('Untitled canvas')
    expect(mocks.navigate).toHaveBeenCalledWith({
      to: '/studio/canvas/$canvasId',
      params: { canvasId: canvas.id },
    })
  })

  it('opens the canvas templates when Start from a template is clicked', async () => {
    render(<StudioCanvasListPage />)

    await userEvent.click(
      screen.getByRole('button', { name: 'Start from a template' })
    )

    expect(mocks.navigate).toHaveBeenCalledWith({
      to: '/studio/templates',
      search: { tab: 'canvas' },
    })
  })

  it('shows the empty state to an account without canvases', () => {
    render(<StudioCanvasListPage />)

    expect(screen.getByText('No canvases yet')).toBeInTheDocument()
  })

  it('leaves canvases in the recycle bin out of the list', () => {
    const kept = seed('Storyboard')
    const trashed = seed('Old draft')
    useStudioCanvasStore.getState().moveToTrash([trashed.id])

    render(<StudioCanvasListPage />)

    expect(screen.getByRole('heading', { name: kept.name })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Old draft' })).toBeNull()
  })

  it('renames the canvas when the rename dialog is saved', async () => {
    const canvas = seed('Storyboard')
    render(<StudioCanvasListPage />)

    await userEvent.click(
      screen.getByRole('button', { name: 'Rename Storyboard' })
    )
    const input = await screen.findByLabelText('Canvas name')
    await userEvent.clear(input)
    await userEvent.type(input, 'Launch film')
    await userEvent.click(screen.getByRole('button', { name: 'Save' }))

    const stored = useStudioCanvasStore
      .getState()
      .canvases.find((item) => item.id === canvas.id)
    expect(stored?.name).toBe('Launch film')
    expect(
      await screen.findByRole('heading', { name: 'Launch film' })
    ).toBeInTheDocument()
  })

  it('duplicates the canvas under a copy name', async () => {
    seed('Storyboard')
    render(<StudioCanvasListPage />)

    await userEvent.click(
      screen.getByRole('button', { name: 'Duplicate Storyboard' })
    )

    expect(
      await screen.findByRole('heading', { name: 'Storyboard copy' })
    ).toBeInTheDocument()
    expect(useStudioCanvasStore.getState().canvases).toHaveLength(2)
  })

  it('moves the canvas to the recycle bin after confirmation', async () => {
    const canvas = seed('Storyboard')
    render(<StudioCanvasListPage />)

    await userEvent.click(
      screen.getByRole('button', {
        name: 'Move Storyboard to the recycle bin',
      })
    )
    const dialog = await screen.findByRole('alertdialog')
    await userEvent.click(
      within(dialog).getByRole('button', { name: 'Move to recycle bin' })
    )

    const stored = useStudioCanvasStore
      .getState()
      .canvases.find((item) => item.id === canvas.id)
    expect(stored?.deletedAt).toBeTypeOf('number')
    expect(screen.queryByRole('heading', { name: 'Storyboard' })).toBeNull()
  })
})
