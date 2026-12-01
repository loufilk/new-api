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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import type { StudioModel } from '../../lib/catalog'
import { resetStudioMemoryStorage } from '../../storage/studio-db'
import { useStudioTaskStore } from '../../stores/task-store'
import type { StudioCanvasDocument } from '../../types'
import { CanvasNodePanel } from '../components/node-panel'
import { canvasDocument, canvasNode } from './fixtures'

const mocks = vi.hoisted(() => ({
  submit: vi.fn(),
  catalog: {
    imageModels: [] as StudioModel[],
    videoModels: [] as StudioModel[],
    assistant: null,
    isLoading: false,
    isError: false,
    refetch: vi.fn(),
  },
}))

vi.mock('../../lib/task-runner', () => ({ submitStudioTask: mocks.submit }))

vi.mock('../../hooks/use-studio-catalog', () => ({
  useStudioCatalog: () => mocks.catalog,
}))

vi.mock('@tanstack/react-router', () => ({
  Link: (props: { to: string; children?: React.ReactNode }) => (
    <a href={props.to}>{props.children}</a>
  ),
}))

function videoModel(name: string): StudioModel {
  return {
    name,
    kind: 'video',
    group: 'default',
    description: '',
    vendor: '',
    requestPriceUSD: null,
  }
}

function renderPanel(document: StudioCanvasDocument, nodeId: string) {
  const onChange = vi.fn()
  const onCommit = vi.fn()
  const node = document.nodes.find((item) => item.id === nodeId)
  if (!node) throw new Error(`fixture has no node ${nodeId}`)
  render(
    <CanvasNodePanel
      node={node}
      document={document}
      canvasId='canvas-1'
      canvasName='Storyboard'
      onChange={onChange}
      onCommit={onCommit}
    />
  )
  return { onChange, onCommit }
}

describe('CanvasNodePanel', () => {
  beforeEach(() => {
    resetStudioMemoryStorage()
    useStudioTaskStore.setState({ ownerId: 1, hydrated: true, tasks: [] })
    mocks.submit.mockReset()
    mocks.submit.mockImplementation((params) => ({ id: 'task-1', ...params }))
    mocks.catalog.videoModels = [videoModel('sora-2')]
    mocks.catalog.imageModels = []
  })

  it('shows only the text field for a text node', () => {
    renderPanel(
      canvasDocument([canvasNode('note', { kind: 'text', text: 'a fox' })]),
      'note'
    )

    expect(screen.getByLabelText('Text')).toHaveValue('a fox')
    expect(screen.queryByRole('button', { name: 'Generate' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Model' })).toBeNull()
  })

  it('reports typing without a commit and commits when the field loses focus', async () => {
    const { onChange, onCommit } = renderPanel(
      canvasDocument([canvasNode('note', { kind: 'text' })]),
      'note'
    )

    await userEvent.type(screen.getByLabelText('Text'), 'a')
    await userEvent.tab()

    expect(onChange).toHaveBeenCalledWith({ text: 'a' }, false)
    expect(onCommit).toHaveBeenCalledTimes(1)
  })

  it('keeps Generate disabled while the node has no prompt of its own or upstream', () => {
    renderPanel(canvasDocument([canvasNode('clip', { kind: 'video' })]), 'clip')

    expect(screen.getByRole('button', { name: 'Generate' })).toBeDisabled()
  })

  it('shows the Sound switch for a model with audio', () => {
    renderPanel(canvasDocument([canvasNode('clip', { kind: 'video' })]), 'clip')

    expect(screen.getByRole('switch', { name: 'Sound' })).toBeInTheDocument()
  })

  it('hides the Sound switch for a model without audio', () => {
    mocks.catalog.videoModels = [videoModel('kling-v2')]

    renderPanel(canvasDocument([canvasNode('clip', { kind: 'video' })]), 'clip')

    expect(screen.queryByRole('switch', { name: 'Sound' })).toBeNull()
  })

  it('submits with upstream text and stores the task id on the node when Generate is clicked', async () => {
    const document = canvasDocument(
      [
        canvasNode('style', { kind: 'text', text: 'slow motion' }),
        canvasNode('clip', { kind: 'video', text: 'a fox runs' }),
      ],
      [['style', 'clip']]
    )
    const { onChange } = renderPanel(document, 'clip')

    await userEvent.click(screen.getByRole('button', { name: 'Generate' }))

    await waitFor(() =>
      expect(onChange).toHaveBeenCalledWith(
        expect.objectContaining({ taskId: 'task-1', model: 'sora-2' }),
        true
      )
    )
    expect(mocks.submit.mock.calls[0][0]).toMatchObject({
      recipe: { kind: 'video', prompt: 'a fox runs\nslow motion', duration: 4 },
      origin: {
        page: 'canvas',
        canvasId: 'canvas-1',
        canvasName: 'Storyboard',
      },
    })
  })

  it('offers no generation controls when the account has no model for the node', () => {
    mocks.catalog.videoModels = []

    renderPanel(canvasDocument([canvasNode('clip', { kind: 'video' })]), 'clip')

    expect(screen.getByText('No video models available')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Generate' })).toBeNull()
  })
})
