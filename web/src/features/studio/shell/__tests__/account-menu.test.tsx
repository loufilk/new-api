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

import { ROLE } from '@/lib/roles'
import { useAuthStore, type AuthUser } from '@/stores/auth-store'

import { useStudioPreferencesStore } from '../../stores/preferences-store'
import { StudioAccountMenu } from '../account-menu'

const navigate = vi.fn()
const logout = vi.fn()

vi.mock('@tanstack/react-router', () => ({ useNavigate: () => navigate }))
vi.mock('@/context/theme-provider', () => ({
  useTheme: () => ({ theme: 'system', setTheme: vi.fn() }),
}))
vi.mock('@/features/auth/api', () => ({ logout: () => logout() }))

function signIn(user: Partial<AuthUser>) {
  useAuthStore.getState().auth.setUser({
    id: 42,
    username: 'lin',
    role: ROLE.USER,
    group: 'vip',
    quota: 500000,
    ...user,
  })
}

async function openMenu() {
  const user = userEvent.setup()
  render(<StudioAccountMenu />)
  await user.click(screen.getByRole('button', { name: 'Account menu' }))
  return user
}

beforeEach(() => {
  navigate.mockReset()
  logout.mockReset()
  localStorage.clear()
  useStudioPreferencesStore.getState().load(42)
})

describe('studio account menu', () => {
  test('an ordinary user sees the group but no role', async () => {
    signIn({})
    await openMenu()
    expect(await screen.findByText(/vip ·/)).toBeInTheDocument()
    expect(screen.queryByText(/Administrator/)).not.toBeInTheDocument()
  })

  test('an administrator account is labelled as administrator', async () => {
    signIn({ role: ROLE.ADMIN })
    await openMenu()
    expect(await screen.findByText(/Administrator · vip ·/)).toBeInTheDocument()
  })

  test('signing out leaves the studio only and never ends the main-site session', async () => {
    signIn({})
    const user = await openMenu()
    await user.click(
      await screen.findByRole('menuitem', { name: 'Sign out of Studio' })
    )

    expect(
      await screen.findByText(
        'This only signs you out of Wanchuan Studio. You stay signed in to the Wanchuan main site.'
      )
    ).toBeInTheDocument()
    expect(useStudioPreferencesStore.getState().signedOut).toBe(false)

    await user.click(screen.getByRole('button', { name: 'Sign out of Studio' }))
    expect(useStudioPreferencesStore.getState().signedOut).toBe(true)
    expect(logout).not.toHaveBeenCalled()
    expect(useAuthStore.getState().auth.user?.id).toBe(42)
  })

  test('the menu links back to the main site', async () => {
    signIn({})
    const user = await openMenu()
    await user.click(
      await screen.findByRole('menuitem', {
        name: 'Back to Wanchuan main site',
      })
    )
    expect(navigate).toHaveBeenCalledWith({ to: '/dashboard' })
  })
})
