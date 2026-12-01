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
import { StudioImagePage } from '../../pages/image'
import { resetStudioMemoryStorage } from '../../storage/studio-db'
import { useStudioAssetStore } from '../../stores/asset-store'
import { useStudioDraftStore } from '../../stores/draft-store'
import { useStudioPreferencesStore } from '../../stores/preferences-store'
import { useStudioTaskStore } from '../../stores/task-store'
import type { StudioTask } from '../../types'

const mocks = vi.hoisted(() => ({
  navigate: vi.fn(),
  refetch: vi.fn(),
  submit: vi.fn(),
  retry: vi.fn(),
  canRetry: vi.fn(),
  catalog: {
    imageModels: [] as StudioModel[],
    isLoading: false,
    isError: false,
  },
}))

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => mocks.navigate,
}))

vi.mock('../../hooks/use-studio-catalog', () => ({
  useStudioCatalog: () => ({
    ...mocks.catalog,
    videoModels: [],
    assistant: null,
    refetch: mocks.refetch,
  }),
}))

vi.mock('../../lib/task-runner', () => ({
  submitStudioTask: mocks.submit,
  retryStudioTask: mocks.retry,
  canRetryStudioTask: mocks.canRetry,
}))

function imageModel(name: string, requestPriceUSD: number | null): StudioModel {
  return {
    name,
    kind: 'image',
    group: 'default',
    description: '',
    vendor: '',
    requestPriceUSD,
  }
}

function failedTask(error: string): StudioTask {
  return {
    id: 'task-1',
    recipe: {
      kind: 'image',
      mode: 'generate',
      prompt: 'A red kite',
      model: 'gpt-image-1',
      ratio: 'auto',
      resolution: '1k',
      count: 1,
    },
    status: 'failed',
    origin: { page: 'image' },
    error,
    assetIds: [],
    createdAt: 1,
  }
}

describe('StudioImagePage', () => {
  beforeEach(() => {
    resetStudioMemoryStorage()
    useStudioDraftStore.getState().reset()
    useStudioAssetStore.setState({ ownerId: null, assets: [] })
    useStudioTaskStore.setState({ ownerId: null, tasks: [] })
    useStudioPreferencesStore.setState({ ownerId: null, favoriteModels: [] })
    mocks.catalog.imageModels = [imageModel('gpt-image-1', 0.04)]
    mocks.catalog.isLoading = false
    mocks.catalog.isError = false
    mocks.canRetry.mockReturnValue(false)
  })

  it('shows the estimated cost before generating and submits the typed prompt as an image recipe', async () => {
    const user = userEvent.setup()
    render(<StudioImagePage />)

    await user.type(screen.getByLabelText('Prompt text'), 'A red kite')
    const cost = screen.getByText(/^Estimated \S/)
    expect(cost).toBeVisible()
    expect(mocks.submit).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Generate' }))

    expect(mocks.submit).toHaveBeenCalledTimes(1)
    expect(mocks.submit).toHaveBeenCalledWith(
      expect.objectContaining({
        recipe: {
          kind: 'image',
          mode: 'generate',
          prompt: 'A red kite',
          model: 'gpt-image-1',
          ratio: 'auto',
          resolution: '1k',
          count: 1,
        },
        origin: { page: 'image' },
        model: mocks.catalog.imageModels[0],
        files: [],
      })
    )
    expect(cost).toHaveTextContent(
      `Estimated ${mocks.submit.mock.calls[0][0].estimatedCost}`
    )
  })

  it('submits with Ctrl+Enter from the prompt box', async () => {
    const user = userEvent.setup()
    render(<StudioImagePage />)

    await user.type(screen.getByLabelText('Prompt text'), 'A red kite')
    await user.keyboard('{Control>}{Enter}{/Control}')

    expect(mocks.submit).toHaveBeenCalledTimes(1)
  })

  it('does not submit while the prompt is empty', async () => {
    const user = userEvent.setup()
    render(<StudioImagePage />)

    await user.click(screen.getByRole('button', { name: 'Generate' }))

    expect(mocks.submit).not.toHaveBeenCalled()
  })

  it('shows "Billed by usage" when the model has no per-request price', () => {
    mocks.catalog.imageModels = [imageModel('gpt-image-1', null)]
    render(<StudioImagePage />)

    expect(screen.getByText('Billed by usage')).toBeVisible()
  })

  it('fills the prompt box when an example prompt is clicked', async () => {
    const user = userEvent.setup()
    render(<StudioImagePage />)

    await user.click(
      screen.getByRole('button', { name: /^A ceramic coffee cup/ })
    )

    expect(screen.getByLabelText('Prompt text')).toHaveValue(
      'A ceramic coffee cup on a wooden table, soft morning light, product photo'
    )
  })

  it('hides tabs no model supports and falls back to the first visible tab', () => {
    mocks.catalog.imageModels = [imageModel('gpt-image-1', 0.04)]
    useStudioDraftStore.getState().setImage({ tab: 'upscale' })
    render(<StudioImagePage />)

    expect(screen.getByRole('tab', { name: 'Generate image' })).toHaveAttribute(
      'aria-selected',
      'true'
    )
    expect(screen.getByRole('tab', { name: 'Edit image' })).toBeVisible()
    expect(screen.queryByRole('tab', { name: 'Make sharper' })).toBeNull()
  })

  it('hides the reference area for a model without reference support', () => {
    mocks.catalog.imageModels = [imageModel('dall-e-3', 0.04)]
    render(<StudioImagePage />)

    expect(screen.queryByText('Reference images')).toBeNull()
  })

  it('renders the failure reason and retries the task when Retry is clicked', async () => {
    const user = userEvent.setup()
    mocks.canRetry.mockReturnValue(true)
    useStudioTaskStore.setState({
      tasks: [failedTask('Upstream refused the request')],
    })
    render(<StudioImagePage />)

    expect(screen.getByRole('alert')).toHaveTextContent(
      'Upstream refused the request'
    )
    await user.click(screen.getByRole('button', { name: 'Retry' }))

    expect(mocks.retry).toHaveBeenCalledWith('task-1')
  })

  it('offers Edit and resubmit and Dismiss, but no Retry, when the inputs are gone', async () => {
    const user = userEvent.setup()
    useStudioTaskStore.setState({ tasks: [failedTask('Generation failed')] })
    render(<StudioImagePage />)

    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull()
    expect(
      screen.getByRole('button', { name: 'Edit and resubmit' })
    ).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Dismiss' }))

    expect(useStudioTaskStore.getState().tasks).toEqual([])
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('reloads the catalog when Retry is clicked on the error state', async () => {
    const user = userEvent.setup()
    mocks.catalog.isError = true
    render(<StudioImagePage />)

    await user.click(await screen.findByRole('button', { name: 'Retry' }))

    expect(mocks.refetch).toHaveBeenCalledTimes(1)
  })
})
