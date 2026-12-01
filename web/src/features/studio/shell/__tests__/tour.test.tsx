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
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { useStudioPreferencesStore } from '../../stores/preferences-store'
import { useStudioShellStore } from '../../stores/shell-store'
import { useStudioTaskStore } from '../../stores/task-store'
import { StudioTour } from '../tour'

const navigate = vi.fn()
let mobile = false

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => navigate,
  useRouterState: () => '/studio',
}))
vi.mock('@/hooks/use-mobile', () => ({ useIsMobile: () => mobile }))

beforeEach(() => {
  mobile = false
  navigate.mockReset()
  localStorage.clear()
  useStudioShellStore.setState({ tourStep: null })
  useStudioTaskStore.setState({ tasks: [] })
  useStudioPreferencesStore.getState().load(42)
})

describe('studio guided tour', () => {
  test('a first visit offers the tour once and "Maybe later" never offers it again', async () => {
    const user = userEvent.setup()
    const view = render(<StudioTour />)
    expect(
      await screen.findByRole('dialog', { name: 'Welcome to Wanchuan Studio' })
    ).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Maybe later' }))
    expect(useStudioPreferencesStore.getState().welcomeSeen).toBe(true)
    expect(useStudioShellStore.getState().tourStep).toBeNull()

    view.unmount()
    useStudioPreferencesStore.getState().load(42)
    render(<StudioTour />)
    expect(
      screen.queryByRole('dialog', { name: 'Welcome to Wanchuan Studio' })
    ).not.toBeInTheDocument()
  })

  test('the welcome dialog does not interrupt a running generation', () => {
    useStudioTaskStore.setState({
      tasks: [
        {
          id: 't1',
          status: 'running',
          origin: { page: 'image' },
          assetIds: [],
          createdAt: 1,
          recipe: {
            kind: 'image',
            mode: 'generate',
            prompt: 'p',
            model: 'm',
            ratio: 'auto',
            resolution: '1k',
            count: 1,
          },
        },
      ],
    })
    render(<StudioTour />)
    expect(
      screen.queryByRole('dialog', { name: 'Welcome to Wanchuan Studio' })
    ).not.toBeInTheDocument()
  })

  test('the desktop tour has six steps with progress, previous, next and skip', async () => {
    const user = userEvent.setup()
    render(<StudioTour />)
    await user.click(await screen.findByRole('button', { name: 'Start tour' }))

    expect(screen.getByText('1／6')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Previous' })).toBeDisabled()

    await user.click(screen.getByRole('button', { name: 'Next' }))
    await user.click(screen.getByRole('button', { name: 'Next' }))
    expect(screen.getByText('3／6')).toBeInTheDocument()
    // Step three points at the composer, which lives on the image page.
    expect(navigate).toHaveBeenCalledWith({ to: '/studio/image' })

    await user.click(screen.getByRole('button', { name: 'Previous' }))
    expect(screen.getByText('2／6')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Skip' }))
    expect(screen.queryByText('2／6')).not.toBeInTheDocument()
  })

  test('the last step closes the tour', async () => {
    const user = userEvent.setup()
    useStudioPreferencesStore.getState().markWelcomeSeen()
    useStudioShellStore.setState({ tourStep: 5 })
    render(<StudioTour />)

    await user.click(screen.getByRole('button', { name: 'Done' }))
    expect(useStudioShellStore.getState().tourStep).toBeNull()
  })

  test('phones get the short four-step tour', () => {
    mobile = true
    useStudioPreferencesStore.getState().markWelcomeSeen()
    useStudioShellStore.setState({ tourStep: 0 })
    render(<StudioTour />)
    expect(screen.getByText('1／4')).toBeInTheDocument()
  })
})
