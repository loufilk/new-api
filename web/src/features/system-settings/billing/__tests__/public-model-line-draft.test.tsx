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
import { act, cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { PublicModelLineSettings } from '../public-model-line-settings'

afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

it('pins a public line draft to its original revision across a background refresh', async () => {
  const user = userEvent.setup()
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  useAuthStore.getState().auth.setUser({ id: 1, role: 100, username: 'admin' })
  const settings = (revision: number, label: string) => ({
    revision,
    groups: { paid: { label, id: 'line-1' } },
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: settings(1, 'Initial') },
  })
  const put = vi.spyOn(api, 'put').mockRejectedValue(new Error('unexpected write'))
  render(
    <QueryClientProvider client={client}>
      <PublicModelLineSettings groupRatios='{"paid":1}' />
    </QueryClientProvider>
  )
  await user.selectOptions(await screen.findByRole('combobox'), 'paid')
  const name = screen.getByLabelText('Public display name')
  await user.clear(name)
  await user.type(name, 'My draft')
  await user.click(screen.getByRole('button', { name: 'Update public line' }))
  act(() => {
    client.setQueriesData({ queryKey: ['admin-public-model-lines'] }, settings(2, 'Latest'))
  })
  expect(await screen.findByRole('alert')).toHaveTextContent('Latest')
  expect(name).toHaveValue('My draft')
  expect(screen.getByRole('button', { name: 'Unpublish line' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Update public line' })).toBeDisabled()
  await user.click(screen.getByRole('button', { name: 'Discard display draft' }))
  await user.selectOptions(screen.getByRole('combobox'), 'paid')
  expect(screen.getByLabelText('Public display name')).toHaveValue('Latest')
  expect(put).not.toHaveBeenCalled()
})
