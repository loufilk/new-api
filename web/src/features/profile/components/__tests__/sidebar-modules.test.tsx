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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useAuthStore } from '@/stores/auth-store'

import { SidebarModulesCard } from '../sidebar-modules-card'

const savedConfig = {
  chat: { enabled: true, playground: false, image: true, chat: false },
}
const selfResponse = {
  data: {
    success: true,
    data: { sidebar_modules: JSON.stringify(savedConfig) },
  },
}
let queryClient: QueryClient

beforeEach(() => {
  queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  queryClient.setQueryData(STATUS_QUERY_KEY, {})
  useAuthStore.getState().auth.setUser({
    id: 7,
    username: 'sidebar-test',
    role: 1,
  })
})

afterEach(() => {
  queryClient.clear()
  useAuthStore.getState().auth.reset()
})

function renderCard() {
  return render(
    <QueryClientProvider client={queryClient}>
      <SidebarModulesCard />
    </QueryClientProvider>
  )
}

describe('sidebar module preferences', () => {
  test('waits for the saved preferences before editing and preserves the retired setting on reset', async () => {
    let resolveGet!: (response: typeof selfResponse) => void
    const pending = new Promise<typeof selfResponse>((resolve) => {
      resolveGet = resolve
    })
    vi.spyOn(api, 'get').mockReturnValueOnce(pending)
    const put = vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: true },
    })
    const user = userEvent.setup()
    renderCard()

    const save = screen.getByRole('button', { name: 'Save Changes' })
    const reset = screen.getByRole('button', { name: 'Reset to Default' })
    const firstSwitch = screen.getAllByRole('switch')[0]
    expect(save).toBeDisabled()
    expect(reset).toBeDisabled()
    expect(firstSwitch).toHaveAttribute('aria-disabled', 'true')
    await user.click(firstSwitch)
    await user.click(save)
    expect(firstSwitch).toHaveAttribute('aria-checked', 'true')
    expect(put).not.toHaveBeenCalled()

    await act(async () => resolveGet(selfResponse))
    await waitFor(() => expect(save).toBeEnabled())
    const playground = screen.getByRole('switch', { name: 'Text Generation' })
    expect(playground).toHaveAttribute('aria-checked', 'false')
    await user.click(reset)
    expect(playground).toHaveAttribute('aria-checked', 'true')
    await user.click(save)

    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    const body = put.mock.calls[0]?.[1] as { sidebar_modules: string }
    expect(JSON.parse(body.sidebar_modules).chat).toEqual({
      enabled: true,
      playground: true,
      image: true,
      chat: false,
    })
    await waitFor(() =>
      expect(useAuthStore.getState().auth.user?.sidebar_modules).toBe(
        body.sidebar_modules
      )
    )
  })

  test('keeps edits blocked after a load failure until retry succeeds', async () => {
    const get = vi
      .spyOn(api, 'get')
      .mockRejectedValueOnce(new Error('network unavailable'))
      .mockResolvedValueOnce(selfResponse)
    const put = vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: true },
    })
    const user = userEvent.setup()
    renderCard()

    const retry = await screen.findByRole('button', { name: 'Retry' })
    const save = screen.getByRole('button', { name: 'Save Changes' })
    expect(save).toBeDisabled()
    expect(
      screen.getByRole('button', { name: 'Reset to Default' })
    ).toBeDisabled()
    for (const toggle of screen.getAllByRole('switch')) {
      expect(toggle).toHaveAttribute('aria-disabled', 'true')
    }
    await user.click(save)
    expect(put).not.toHaveBeenCalled()

    await user.click(retry)
    await waitFor(() => expect(save).toBeEnabled())
    expect(get).toHaveBeenCalledTimes(2)
    const playground = screen.getByRole('switch', { name: 'Text Generation' })
    expect(playground).toHaveAttribute('aria-checked', 'false')
    await user.click(playground)
    await user.click(save)
    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
  })

  test.each(['switch', 'logout', 'relogin'] as const)(
    'ignores a completed save after %s changes the request owner',
    async (change) => {
      let resolvePut!: (response: { data: { success: boolean } }) => void
      vi.spyOn(api, 'get').mockResolvedValue(selfResponse)
      vi.spyOn(api, 'put').mockReturnValueOnce(
        new Promise((resolve) => {
          resolvePut = resolve
        })
      )
      const success = vi.spyOn(toast, 'success')
      const user = userEvent.setup()
      renderCard()
      const save = screen.getByRole('button', { name: 'Save Changes' })
      await waitFor(() => expect(save).toBeEnabled())
      await user.click(save)

      const nextUser = {
        id: change === 'relogin' ? 7 : 8,
        username: 'next-user',
        role: 1,
      }
      act(() => {
        if (change === 'switch') useAuthStore.getState().auth.setUser(nextUser)
        else {
          useAuthStore.getState().auth.reset()
          if (change === 'relogin') {
            useAuthStore.getState().auth.setUser(nextUser)
          }
        }
      })
      await act(async () => resolvePut({ data: { success: true } }))

      expect(useAuthStore.getState().auth.user).toEqual(
        change === 'logout' ? null : nextUser
      )
      expect(success).not.toHaveBeenCalled()
    }
  )

  test('merges saved preferences into the current user without overwriting concurrent profile changes', async () => {
    let resolvePut!: (response: { data: { success: boolean } }) => void
    vi.spyOn(api, 'get').mockResolvedValue(selfResponse)
    const put = vi.spyOn(api, 'put').mockReturnValueOnce(
      new Promise((resolve) => {
        resolvePut = resolve
      })
    )
    const user = userEvent.setup()
    renderCard()
    const save = screen.getByRole('button', { name: 'Save Changes' })
    await waitFor(() => expect(save).toBeEnabled())
    await user.click(save)

    const updatedUser = {
      id: 7,
      username: 'sidebar-test',
      role: 1,
      display_name: 'Updated profile',
      email: 'updated@example.test',
    }
    act(() => useAuthStore.getState().auth.setUser(updatedUser))
    await act(async () => resolvePut({ data: { success: true } }))

    const body = put.mock.calls[0]?.[1] as { sidebar_modules: string }
    expect(useAuthStore.getState().auth.user).toEqual({
      ...updatedUser,
      sidebar_modules: body.sidebar_modules,
    })
  })

  test('does not let an old save failure clear a new account save or report an error', async () => {
    let rejectOld!: (error: Error) => void
    let resolveNew!: (response: { data: { success: boolean } }) => void
    vi.spyOn(api, 'get').mockResolvedValue(selfResponse)
    vi.spyOn(api, 'put')
      .mockReturnValueOnce(
        new Promise((_resolve, reject) => {
          rejectOld = reject
        })
      )
      .mockReturnValueOnce(
        new Promise((resolve) => {
          resolveNew = resolve
        })
      )
    const error = vi.spyOn(toast, 'error')
    const user = userEvent.setup()
    renderCard()
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Save Changes' })).toBeEnabled()
    )
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    act(() =>
      useAuthStore.getState().auth.setUser({
        id: 8,
        username: 'next-user',
        role: 1,
      })
    )
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Save Changes' })).toBeEnabled()
    )
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))
    await act(async () => rejectOld(new Error('old account save failed')))
    expect(screen.getByRole('button', { name: 'Saving...' })).toBeDisabled()
    expect(error).not.toHaveBeenCalled()
    expect(useAuthStore.getState().auth.user?.id).toBe(8)

    await act(async () => resolveNew({ data: { success: true } }))
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Save Changes' })).toBeEnabled()
    )
  })
})
