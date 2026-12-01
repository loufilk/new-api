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
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { cancelStudioTask } from '../../lib/task-runner'
import { useStudioStorageStore } from '../../storage/studio-db'
import { useStudioShellStore } from '../../stores/shell-store'
import { useStudioTaskStore } from '../../stores/task-store'
import type { StudioTask, StudioTaskStatus } from '../../types'
import { TaskPanel } from '../task-panel'

vi.mock('@tanstack/react-router', () => ({ useNavigate: () => vi.fn() }))
vi.mock('../../lib/task-runner', () => ({
  cancelStudioTask: vi.fn(),
  retryStudioTask: vi.fn(),
  canRetryStudioTask: (task: StudioTask) => task.status === 'failed',
}))

function makeTask(id: string, status: StudioTaskStatus): StudioTask {
  return {
    id,
    status,
    origin: { page: 'image' },
    assetIds: [],
    createdAt: 1,
    startedAt: status === 'queued' ? undefined : 1000,
    finishedAt:
      status === 'succeeded' || status === 'failed' ? 4000 : undefined,
    estimatedCost: status === 'queued' ? undefined : '$0.04',
    error: status === 'failed' ? 'upstream refused the prompt' : undefined,
    recipe: {
      kind: 'image',
      mode: 'generate',
      prompt: `prompt ${id}`,
      model: 'gpt-image-1',
      ratio: 'auto',
      resolution: '1k',
      count: 1,
    },
  }
}

beforeEach(() => {
  useStudioShellStore.setState({ taskPanelOpen: false })
  useStudioStorageStore.setState({ mode: 'local' })
  useStudioTaskStore.setState({
    tasks: [
      makeTask('a', 'queued'),
      makeTask('b', 'running'),
      makeTask('c', 'succeeded'),
      makeTask('d', 'failed'),
    ],
  })
})

describe('studio task panel', () => {
  test('the trigger shows how many tasks are in progress', () => {
    render(<TaskPanel />)
    expect(screen.getByLabelText('2 in progress')).toHaveTextContent('2')
  })

  test('the panel says whether tasks belong to this browser or to the account', async () => {
    const user = userEvent.setup()
    const view = render(<TaskPanel />)
    await user.click(screen.getByRole('button', { name: /Tasks/ }))
    expect(
      await screen.findByText(
        'Generation progress and results for this browser.'
      )
    ).toBeInTheDocument()
    view.unmount()

    useStudioStorageStore.setState({ mode: 'remote' })
    render(<TaskPanel />)
    expect(
      await screen.findByText(
        'Generation progress and results for your account.'
      )
    ).toBeInTheDocument()
  })

  test('the tabs filter by all, in progress, completed and failed', async () => {
    const user = userEvent.setup()
    render(<TaskPanel />)
    await user.click(screen.getByRole('button', { name: /Tasks/ }))

    expect(await screen.findAllByRole('listitem')).toHaveLength(4)
    await user.click(screen.getByRole('tab', { name: 'In progress' }))
    expect(screen.getAllByRole('listitem')).toHaveLength(2)
    await user.click(screen.getByRole('tab', { name: 'Completed' }))
    expect(screen.getByText('prompt c')).toBeInTheDocument()
    expect(screen.getAllByRole('listitem')).toHaveLength(1)
    await user.click(screen.getByRole('tab', { name: 'Failed' }))
    expect(screen.getAllByRole('listitem')).toHaveLength(1)
  })

  test('each row offers the action its status allows', async () => {
    const user = userEvent.setup()
    render(<TaskPanel />)
    await user.click(screen.getByRole('button', { name: /Tasks/ }))

    const row = (prompt: string) => {
      const item = screen.getByText(prompt).closest('li')
      if (!item) throw new Error(`row ${prompt} not found`)
      return within(item)
    }
    await screen.findByText('prompt a')
    expect(
      row('prompt c').getByRole('button', { name: 'View result' })
    ).toBeVisible()
    expect(row('prompt c').getByText('Elapsed 3.0s')).toBeVisible()
    expect(row('prompt c').getByText('Estimated $0.04')).toBeVisible()
    expect(row('prompt a').getByText('Billed by usage')).toBeVisible()
    expect(
      row('prompt d').getByText('upstream refused the prompt')
    ).toBeVisible()
    expect(row('prompt d').getByRole('button', { name: 'Retry' })).toBeVisible()
    expect(row('prompt b').queryByRole('button')).not.toBeInTheDocument()

    await user.click(row('prompt a').getByRole('button', { name: 'Cancel' }))
    expect(cancelStudioTask).toHaveBeenCalledWith('a')
  })
})
