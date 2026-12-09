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
import { useAuthStore } from '@/stores/auth-store'

import { channelSchema } from '../../types'
import { ChannelsProvider, useChannels } from '../channels-provider'
import { OllamaModelsDialog } from '../dialogs/ollama-models-dialog'

const originalAuth = useAuthStore.getState().auth
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  useAuthStore.setState({ auth: originalAuth })
})

const channel = channelSchema.parse({
  id: 4,
  type: 4,
  key: '',
  name: 'Local Ollama',
  base_url: 'https://ollama.example.test',
  status: 1,
  created_time: 1,
  test_time: 0,
  response_time: 0,
  balance_updated_time: 0,
})

function OpenOllamaModels() {
  const { setCurrentRow } = useChannels()
  const [open, setOpen] = useState(false)
  return (
    <>
      <button
        type='button'
        onClick={() => {
          setCurrentRow(channel)
          setOpen(true)
        }}
      >
        Open Ollama models
      </button>
      <OllamaModelsDialog open={open} onOpenChange={setOpen} />
    </>
  )
}

test('Ollama loading lasts through saved-channel fallback and reopening clears the pull draft', async () => {
  type Reply = { data: { success: boolean; data?: string[]; message?: string } }
  let completeLive: (reply: Reply) => void = () => {
    throw new Error('Live request not initialized')
  }
  let completeSaved: (reply: Reply) => void = () => {
    throw new Error('Saved request not initialized')
  }
  const live = new Promise<Reply>((resolve) => {
    completeLive = resolve
  })
  const saved = new Promise<Reply>((resolve) => {
    completeSaved = resolve
  })
  vi.spyOn(api, 'post').mockImplementation(async (url) => {
    if (url === '/api/channel/fetch_models') return live
    throw new Error(`Unexpected POST ${url}`)
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel/fetch_models/4') return saved
    throw new Error(`Unexpected GET ${url}`)
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={client}>
      <ChannelsProvider>
        <OpenOllamaModels />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  await user.click(screen.getByRole('button', { name: 'Open Ollama models' }))
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Refresh' })).toBeDisabled()
  )
  await act(async () => {
    completeLive({ data: { success: false, message: 'Live unavailable' } })
  })
  await waitFor(() =>
    expect(api.get).toHaveBeenCalledWith(
      '/api/channel/fetch_models/4',
      expect.anything()
    )
  )
  expect(screen.getByRole('button', { name: 'Refresh' })).toBeDisabled()
  await act(async () => {
    completeSaved({ data: { success: true, data: ['fallback-model'] } })
  })
  expect(
    await screen.findByRole('checkbox', { name: 'Select model fallback-model' })
  ).toBeChecked()
  expect(screen.getByRole('button', { name: 'Refresh' })).toBeEnabled()
  await user.type(screen.getByLabelText('Pull model'), 'unsaved-pull')
  await user.keyboard('{Escape}')
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  await user.click(screen.getByRole('button', { name: 'Open Ollama models' }))
  expect(screen.getByLabelText('Pull model')).toHaveValue('')
  expect(
    await screen.findByRole('checkbox', { name: 'Select model fallback-model' })
  ).toBeChecked()
  client.clear()
})

test('reopening the same Ollama channel ignores an old model response while the new read stays loading', async () => {
  type Reply = { data: { success: boolean; data: string[] } }
  let completeFirst: (reply: Reply) => void = () => {
    throw new Error('Request not initialized')
  }
  let completeNext: (reply: Reply) => void = () => {
    throw new Error('Request not initialized')
  }
  const first = new Promise<Reply>((resolve) => {
    completeFirst = resolve
  })
  const next = new Promise<Reply>((resolve) => {
    completeNext = resolve
  })
  const post = vi
    .spyOn(api, 'post')
    .mockImplementationOnce(() => first)
    .mockImplementationOnce(() => next)
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={client}>
      <ChannelsProvider>
        <OpenOllamaModels />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  await user.click(screen.getByRole('button', { name: 'Open Ollama models' }))
  await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
  await user.keyboard('{Escape}')
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  await user.click(screen.getByRole('button', { name: 'Open Ollama models' }))
  await waitFor(() => expect(post).toHaveBeenCalledTimes(2))
  await act(async () => {
    completeFirst({ data: { success: true, data: ['obsolete-model'] } })
  })
  expect(
    screen.queryByRole('checkbox', { name: 'Select model obsolete-model' })
  ).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Refresh' })).toBeDisabled()
  await act(async () => {
    completeNext({ data: { success: true, data: ['current-model'] } })
  })
  expect(
    await screen.findByRole('checkbox', { name: 'Select model current-model' })
  ).toBeChecked()
  expect(screen.getByRole('button', { name: 'Refresh' })).toBeEnabled()
  client.clear()
})

test('an old aborted Ollama pull cannot clear the new session pull state', async () => {
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      accessToken: 'synthetic-test-token',
      accessExpiresAt: Math.floor(Date.now() / 1000) + 3600,
    },
  })
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: ['local-model'] },
  })
  let rejectFirst: (error: Error) => void = () => {
    throw new Error('Request not initialized')
  }
  let completeNext: (response: Response) => void = () => {
    throw new Error('Request not initialized')
  }
  const first = new Promise<Response>((_resolve, reject) => {
    rejectFirst = reject
  })
  const next = new Promise<Response>((resolve) => {
    completeNext = resolve
  })
  const fetch = vi
    .fn()
    .mockImplementationOnce(() => first)
    .mockImplementationOnce(() => next)
  vi.stubGlobal('fetch', fetch)
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={client}>
      <ChannelsProvider>
        <OpenOllamaModels />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  await user.click(screen.getByRole('button', { name: 'Open Ollama models' }))
  await screen.findByRole('checkbox', { name: 'Select model local-model' })
  await user.type(screen.getByLabelText('Pull model'), 'first-model')
  await user.click(screen.getByRole('button', { name: 'Pull' }))
  await waitFor(() => expect(fetch).toHaveBeenCalledTimes(1))
  await user.keyboard('{Escape}')
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  await user.click(screen.getByRole('button', { name: 'Open Ollama models' }))
  await user.type(screen.getByLabelText('Pull model'), 'next-model')
  await user.click(screen.getByRole('button', { name: 'Pull' }))
  await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2))
  await act(async () => {
    rejectFirst(new DOMException('Request aborted', 'AbortError'))
  })
  expect(screen.getByRole('button', { name: 'Pulling...' })).toBeDisabled()
  expect(screen.getByLabelText('Pull model')).toHaveValue('next-model')
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      controller.enqueue(new TextEncoder().encode('data: [DONE]\n\n'))
      controller.close()
    },
  })
  await act(async () => {
    completeNext(new Response(body, { status: 200 }))
  })
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Pull' })).toBeEnabled()
  )
  client.clear()
})
