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
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { MarketplaceSourcesDialog } from '../components/marketplace-sources-dialog'

const source = {
  name: 'Approved',
  index_url: 'https://example.invalid/market.json',
}
function showSources() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  })
  render(
    <QueryClientProvider client={client}>
      <MarketplaceSourcesDialog open onOpenChange={() => undefined} />
    </QueryClientProvider>
  )
  return client
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

it('cannot replace a configured list with an empty list while loading or after a read error', async () => {
  let fail!: (error: Error) => void
  const pending = new Promise<never>((_, reject) => {
    fail = reject
  })
  vi.spyOn(api, 'get').mockReturnValue(pending)
  const save = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const client = showSources()
  const button = screen.getByRole('button', { name: 'Save' })
  expect(button).toBeDisabled()
  await act(async () => {
    fail(new Error('offline'))
  })
  await waitFor(() => expect(client.isFetching()).toBe(0))
  expect(button).toBeDisabled()
  fireEvent.click(button)
  expect(save).not.toHaveBeenCalled()
})

it('keeps the edited source visible and blocks a stale save when another administrator changes it', async () => {
  vi.spyOn(api, 'get').mockResolvedValueOnce({
    data: { success: true, data: [source] },
  })
  const client = showSources()
  const name = await screen.findByDisplayValue('Approved')
  fireEvent.change(name, { target: { value: 'Local draft' } })
  expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled()
  await act(async () => {
    client.setQueryData(
      ['task-plugin-marketplace-sources'],
      [{ ...source, name: 'Updated by another admin' }]
    )
  })
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  )
  expect(screen.getByLabelText('Source name')).toHaveValue('Local draft')
})
