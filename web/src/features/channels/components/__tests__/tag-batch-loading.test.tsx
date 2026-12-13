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
import { useState } from 'react'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { ChannelsProvider, useChannels } from '../channels-provider'
import { TagBatchEditDialog } from '../dialogs/tag-batch-edit-dialog'

afterEach(() => vi.restoreAllMocks())

function OpenTagBatchEditor() {
  const { setCurrentTag } = useChannels()
  const [open, setOpen] = useState(false)
  return (
    <>
      <button
        type='button'
        onClick={() => {
          setCurrentTag('production')
          setOpen(true)
        }}
      >
        Open tag editor
      </button>
      <TagBatchEditDialog open={open} onOpenChange={setOpen} />
    </>
  )
}

test('tag editing waits for both reads and retains tag models if the available-model lookup fails', async () => {
  type TagReply = {
    data: { success: boolean; data?: string; message?: string }
  }
  type ModelsReply = {
    data: { success: boolean; data?: { id: string }[]; message?: string }
  }
  let completeTag: (reply: TagReply) => void = () => {
    throw new Error('Tag request not initialized')
  }
  let completeModels: (reply: ModelsReply) => void = () => {
    throw new Error('Model request not initialized')
  }
  const tag = new Promise<TagReply>((resolve) => {
    completeTag = resolve
  })
  const models = new Promise<ModelsReply>((resolve) => {
    completeModels = resolve
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel/tag/models') return tag
    if (url === '/api/channel/models') return models
    if (url === '/api/group/') {
      return { data: { success: true, data: ['default'] } }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={client}>
      <ChannelsProvider>
        <OpenTagBatchEditor />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  await user.click(screen.getByRole('button', { name: 'Open tag editor' }))
  await waitFor(() =>
    expect(api.get).toHaveBeenCalledWith('/api/channel/tag/models', {
      params: { tag: 'production' },
    })
  )
  expect(
    screen.queryByRole('button', { name: 'Save Changes' })
  ).not.toBeInTheDocument()
  await act(async () => {
    completeTag({ data: { success: true, data: 'saved-model' } })
  })
  await waitFor(() =>
    expect(api.get).toHaveBeenCalledWith('/api/channel/models')
  )
  expect(
    screen.queryByRole('button', { name: 'Save Changes' })
  ).not.toBeInTheDocument()
  await act(async () => {
    completeModels({
      data: { success: false, message: 'Model list unavailable' },
    })
  })
  expect(await screen.findByLabelText('Models')).toHaveValue('saved-model')
  expect(screen.getByRole('button', { name: 'Save Changes' })).toBeEnabled()
  client.clear()
})
