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
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { StudioTemplatesPage } from '../../pages/templates'
import { useStudioCanvasStore } from '../../stores/canvas-store'
import { useStudioPreferencesStore } from '../../stores/preferences-store'
import { STUDIO_TEMPLATES } from '../data'

const router = vi.hoisted(() => ({
  search: {} as { tab?: string; template?: string },
  navigate: vi.fn(),
}))
const remake = vi.hoisted(() => vi.fn())

vi.mock('@tanstack/react-router', () => ({
  useSearch: () => router.search,
  useNavigate: () => router.navigate,
}))

vi.mock('../../hooks/use-studio-catalog', () => ({
  useStudioCatalog: () => ({
    imageModels: [{ name: 'flux-pro' }, { name: 'gpt-image-1' }],
    videoModels: [],
  }),
}))

vi.mock('../../lib/actions', () => ({
  useStudioActions: () => ({ remake }),
}))

const imageTemplate = STUDIO_TEMPLATES[0]

beforeEach(() => {
  router.search = {}
  useStudioCanvasStore.setState({ ownerId: null, canvases: [] })
  useStudioPreferencesStore.setState({ ownerId: null, favoriteTemplates: [] })
})

describe('templates page', () => {
  test('clicking a card asks the router to open that template', () => {
    render(<StudioTemplatesPage />)

    fireEvent.click(
      screen.getByRole('button', { name: /Clean white product shot/ })
    )

    const options = router.navigate.mock.calls[0][0]
    expect(options.search({ tab: 'image' })).toEqual({
      tab: 'image',
      template: imageTemplate.id,
    })
  })

  test('Remake on an image template loads its recipe with the suited model', () => {
    router.search = { template: imageTemplate.id }
    render(<StudioTemplatesPage />)

    fireEvent.click(screen.getByRole('button', { name: 'Remake' }))

    expect(remake).toHaveBeenCalledWith({
      kind: 'image',
      mode: 'generate',
      prompt: imageTemplate.prompt,
      model: 'gpt-image-1',
      ratio: '1:1',
      resolution: '1k',
      count: 1,
    })
  })

  test('Remake on a canvas template creates a canvas with fresh node ids and opens it', () => {
    const canvasTemplate = STUDIO_TEMPLATES.find(
      (item) => item.kind === 'canvas'
    )
    router.search = { template: canvasTemplate?.id }
    render(<StudioTemplatesPage />)

    fireEvent.click(screen.getByRole('button', { name: 'Remake' }))

    const created = useStudioCanvasStore.getState().canvases[0]
    expect(created.templateId).toBe(canvasTemplate?.id)
    expect(created.document.nodes).toHaveLength(
      canvasTemplate?.document?.nodes.length ?? 0
    )
    expect(created.document.nodes[0].id).not.toBe(
      canvasTemplate?.document?.nodes[0].id
    )
    expect(router.navigate).toHaveBeenCalledWith({
      to: '/studio/canvas/$canvasId',
      params: { canvasId: created.id },
    })
    expect(remake).not.toHaveBeenCalled()
  })

  test('the favourite button stores the template and reflects the pressed state', () => {
    router.search = { template: imageTemplate.id }
    render(<StudioTemplatesPage />)

    fireEvent.click(screen.getByRole('button', { name: 'Add to favorites' }))

    expect(useStudioPreferencesStore.getState().favoriteTemplates).toEqual([
      imageTemplate.id,
    ])
    expect(
      screen.getByRole('button', { name: 'Remove from favorites' })
    ).toHaveAttribute('aria-pressed', 'true')
  })

  test('a search with no match shows the empty state', () => {
    render(<StudioTemplatesPage />)

    fireEvent.change(
      screen.getByRole('searchbox', { name: 'Search templates' }),
      {
        target: { value: 'zzz-no-such-template' },
      }
    )

    expect(screen.getByText('No templates found')).toBeInTheDocument()
  })
})
