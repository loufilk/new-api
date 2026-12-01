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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { STUDIO_RELEASES } from '../../constants'
import { StudioHomePage } from '../../pages/home'
import { resetStudioMemoryStorage } from '../../storage/studio-db'
import { useStudioAssetStore } from '../../stores/asset-store'
import { useStudioCanvasStore } from '../../stores/canvas-store'
import { useStudioDraftStore } from '../../stores/draft-store'
import { useStudioPreferencesStore } from '../../stores/preferences-store'

const navigateMock = vi.hoisted(() => vi.fn())

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => navigateMock,
  Link: (props: { to: string; children?: React.ReactNode }) => (
    <a href={props.to}>{props.children}</a>
  ),
}))

describe('StudioHomePage', () => {
  beforeEach(() => {
    resetStudioMemoryStorage()
    navigateMock.mockReset()
    useStudioDraftStore.getState().reset()
    useStudioAssetStore.setState({ ownerId: null, assets: [] })
    useStudioCanvasStore.setState({ ownerId: null, canvases: [] })
    useStudioPreferencesStore.setState({
      ownerId: null,
      dismissedAnnouncements: [],
    })
  })

  it('fills the image draft and opens the image page when Start generating is clicked', async () => {
    const user = userEvent.setup()
    render(<StudioHomePage />)

    await user.type(
      screen.getByLabelText('Describe what you want to create'),
      'A red kite'
    )
    await user.click(screen.getByRole('button', { name: 'Start generating' }))

    const image = useStudioDraftStore.getState().image
    expect(image.tab).toBe('generate')
    expect(image.prompt).toBe('A red kite')
    expect(image.references).toEqual([])
    expect(navigateMock).toHaveBeenCalledWith({ to: '/studio/image' })
  })

  it('fills the video text draft and opens the video page when Video is chosen', async () => {
    const user = userEvent.setup()
    render(<StudioHomePage />)

    await user.click(screen.getByRole('button', { name: 'Video' }))
    await user.type(
      screen.getByLabelText('Describe what you want to create'),
      'Waves at night'
    )
    await user.click(screen.getByRole('button', { name: 'Start generating' }))

    const video = useStudioDraftStore.getState().video
    expect(video.tab).toBe('text')
    expect(video.prompt).toBe('Waves at night')
    expect(navigateMock).toHaveBeenCalledWith({ to: '/studio/video' })
  })

  it('keeps Start generating disabled while nothing is entered', () => {
    render(<StudioHomePage />)

    expect(
      screen.getByRole('button', { name: 'Start generating' })
    ).toBeDisabled()
  })

  it('creates a canvas and opens it when New canvas is clicked', async () => {
    const user = userEvent.setup()
    render(<StudioHomePage />)

    await user.click(screen.getByRole('button', { name: 'New canvas' }))

    const canvases = useStudioCanvasStore.getState().canvases
    expect(canvases).toHaveLength(1)
    expect(canvases[0].name).toBe('Untitled canvas')
    expect(navigateMock).toHaveBeenCalledWith({
      to: '/studio/canvas/$canvasId',
      params: { canvasId: canvases[0].id },
    })
  })

  it('hides the announcement after it is dismissed', async () => {
    const user = userEvent.setup()
    render(<StudioHomePage />)
    expect(screen.getByText(STUDIO_RELEASES[0].title)).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Dismiss' }))

    expect(screen.queryByText(STUDIO_RELEASES[0].title)).toBeNull()
    expect(useStudioPreferencesStore.getState().dismissedAnnouncements).toEqual(
      [STUDIO_RELEASES[0].id]
    )
  })

  it('offers examples that fill the input to an account with no works', async () => {
    const user = userEvent.setup()
    render(<StudioHomePage />)
    expect(screen.queryByRole('link', { name: 'View all' })).toBeNull()

    await user.click(
      screen.getByRole('button', {
        name: 'A poster for a summer music festival, bold colors, clean layout',
      })
    )

    expect(
      screen.getByLabelText('Describe what you want to create')
    ).toHaveValue(
      'A poster for a summer music festival, bold colors, clean layout'
    )
    expect(
      screen.getByRole('button', { name: 'Start creating' })
    ).toBeInTheDocument()
  })

  it('lists recent works with a link to all assets once the account has some', () => {
    useStudioAssetStore.setState({
      assets: [
        {
          id: 'a1',
          kind: 'work',
          mediaType: 'image',
          name: 'Harbor sketch',
          source: { type: 'url', url: 'https://example.com/a1.png' },
          favorite: false,
          createdAt: 1,
          updatedAt: 2,
        },
      ],
    })

    render(<StudioHomePage />)

    expect(screen.getByText('Harbor sketch')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'View all' })).toHaveAttribute(
      'href',
      '/studio/assets'
    )
  })
})
