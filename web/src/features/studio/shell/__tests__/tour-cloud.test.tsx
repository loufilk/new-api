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

import { installFakeStudioGateway } from '../../storage/__tests__/fake-gateway'
import {
  initStudioStorage,
  resetStudioMemoryStorage,
  resetStudioStorage,
} from '../../storage/studio-db'
import { useStudioPreferencesStore } from '../../stores/preferences-store'
import { useStudioShellStore } from '../../stores/shell-store'
import { useStudioTaskStore } from '../../stores/task-store'
import { StudioTour } from '../tour'

vi.mock('@/lib/api', () => ({
  api: { get: vi.fn(), put: vi.fn(), delete: vi.fn() },
}))
vi.mock('sonner', () => ({ toast: { info: vi.fn(), error: vi.fn() } }))
vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
  useRouterState: () => '/studio',
}))
vi.mock('@/hooks/use-mobile', () => ({ useIsMobile: () => false }))

const WELCOME = { name: 'Welcome to Wanchuan Studio' }
let gateway: ReturnType<typeof installFakeStudioGateway>

beforeEach(async () => {
  localStorage.clear()
  resetStudioStorage()
  resetStudioMemoryStorage()
  gateway = installFakeStudioGateway()
  useStudioShellStore.setState({ tourStep: null })
  useStudioTaskStore.setState({ tasks: [] })
  await initStudioStorage()
})

describe('welcome dialog with cloud storage', () => {
  test('a second browser of the same account is not welcomed again', async () => {
    const user = userEvent.setup()
    useStudioPreferencesStore.getState().load(42)
    await useStudioPreferencesStore.getState().sync()
    const first = render(<StudioTour />)
    await user.click(await screen.findByRole('button', { name: 'Maybe later' }))
    await vi.waitFor(() =>
      expect(gateway.records.get('records/preferences/studio')).toMatchObject({
        welcomeSeen: true,
      })
    )
    first.unmount()

    // Another browser: nothing cached, same account.
    localStorage.clear()
    useStudioPreferencesStore.getState().load(42)
    render(<StudioTour />)
    expect(screen.queryByRole('dialog', WELCOME)).not.toBeInTheDocument()

    await useStudioPreferencesStore.getState().sync()
    expect(useStudioPreferencesStore.getState().welcomeSeen).toBe(true)
    expect(screen.queryByRole('dialog', WELCOME)).not.toBeInTheDocument()
  })

  test('a new account is welcomed only after its server copy has been read', async () => {
    useStudioPreferencesStore.getState().load(42)
    render(<StudioTour />)
    expect(screen.queryByRole('dialog', WELCOME)).not.toBeInTheDocument()

    await useStudioPreferencesStore.getState().sync()

    expect(await screen.findByRole('dialog', WELCOME)).toBeInTheDocument()
  })
})
