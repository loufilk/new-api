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

import type { StudioModel } from '../../lib/catalog'
import { StudioVideoPage } from '../../pages/video'
import { resetStudioMemoryStorage } from '../../storage/studio-db'
import { useStudioAssetStore } from '../../stores/asset-store'
import { useStudioDraftStore } from '../../stores/draft-store'
import { useStudioTaskStore } from '../../stores/task-store'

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

vi.mock('../../lib/task-runner', () => ({
  submitStudioTask: mocks.submit,
  canRetryStudioTask: () => false,
  retryStudioTask: vi.fn(),
  cancelStudioTask: vi.fn(),
}))

vi.mock('../../hooks/use-studio-catalog', () => ({
  useStudioCatalog: () => mocks.catalog,
}))

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
  Link: (props: { to: string; children?: React.ReactNode }) => (
    <a href={props.to}>{props.children}</a>
  ),
}))

function model(name: string): StudioModel {
  return {
    name,
    kind: 'video',
    group: 'default',
    description: '',
    vendor: '',
    requestPriceUSD: null,
  }
}

describe('StudioVideoPage', () => {
  beforeEach(() => {
    resetStudioMemoryStorage()
    mocks.submit.mockReset()
    mocks.catalog.videoModels = [model('kling-v2')]
    useStudioDraftStore.getState().reset()
    useStudioTaskStore.setState({ ownerId: null, tasks: [] })
    useStudioAssetStore.setState({ ownerId: null, assets: [] })
  })

  it('submits the text recipe with the selected parameters when Generate is clicked', async () => {
    const user = userEvent.setup()
    render(<StudioVideoPage />)

    await user.type(screen.getByLabelText('Prompt text'), 'A boat at dawn')
    await user.click(screen.getByRole('button', { name: 'push in' }))
    await user.click(screen.getByRole('button', { name: '10s' }))
    await user.click(screen.getByRole('button', { name: 'Generate' }))

    expect(mocks.submit).toHaveBeenCalledTimes(1)
    expect(mocks.submit).toHaveBeenCalledWith({
      recipe: {
        kind: 'video',
        mode: 'text',
        prompt: 'A boat at dawn, push in',
        model: 'kling-v2',
        ratio: '16:9',
        resolution: '720p',
        duration: 10,
        audio: false,
      },
      origin: { page: 'video' },
      model: mocks.catalog.videoModels[0],
      files: [],
      estimatedCost: null,
    })
  })

  it('keeps Generate disabled while the text prompt is empty', () => {
    render(<StudioVideoPage />)

    expect(screen.getByRole('button', { name: 'Generate' })).toBeDisabled()
  })

  it('hides the Sound switch for a model without audio', () => {
    render(<StudioVideoPage />)

    expect(screen.queryByRole('switch', { name: 'Sound' })).toBeNull()
  })

  it('shows the Sound switch for a model with audio', () => {
    mocks.catalog.videoModels = [model('sora-2')]

    render(<StudioVideoPage />)

    expect(screen.getByRole('switch', { name: 'Sound' })).toBeInTheDocument()
  })

  it('omits the first and last frame tab when no model supports it', () => {
    mocks.catalog.videoModels = [model('sora-2')]

    render(<StudioVideoPage />)

    expect(
      screen.getByRole('tab', { name: 'Image to video' })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('tab', { name: 'First and last frame' })
    ).toBeNull()
  })

  it('shows the failure reason and an edit entry for a failed task that cannot be retried', () => {
    useStudioTaskStore.setState({
      tasks: [
        {
          id: 't1',
          recipe: {
            kind: 'video',
            mode: 'text',
            prompt: 'A boat',
            model: 'kling-v2',
            ratio: '16:9',
            resolution: '720p',
            duration: 5,
            audio: false,
          },
          status: 'failed',
          origin: { page: 'video' },
          error: 'Upstream refused the request',
          assetIds: [],
          createdAt: 1,
        },
      ],
    })

    render(<StudioVideoPage />)

    expect(screen.getByRole('alert')).toHaveTextContent(
      'Upstream refused the request'
    )
    expect(
      screen.getByRole('button', { name: 'Edit and resubmit' })
    ).toBeInTheDocument()
  })
})
