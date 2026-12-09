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
import userEvent from '@testing-library/user-event'
import { useLayoutEffect, type ReactNode } from 'react'
import { toast } from 'sonner'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { channelSchema, type Channel } from '../../types'
import { ChannelsProvider, useChannels } from '../channels-provider'
import { BalanceQueryDialog } from '../dialogs/balance-query-dialog'
import { MultiKeyManageDialog } from '../dialogs/multi-key-manage-dialog'
import { TagBatchEditDialog } from '../dialogs/tag-batch-edit-dialog'

const clients: QueryClient[] = []

beforeEach(() => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
})

afterEach(async () => {
  cleanup()
  for (const client of clients.splice(0)) {
    await client.cancelQueries()
    client.clear()
  }
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
  localStorage.clear()
})

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((accept, decline) => {
    resolve = accept
    reject = decline
  })
  return { promise, resolve, reject }
}

function channel(id: number, type = 1): Channel {
  return channelSchema.parse({
    id,
    type,
    key: '',
    name: `Channel ${id}`,
    status: 1,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance: 0,
    balance_updated_time: 0,
    channel_info: {
      is_multi_key: true,
      multi_key_size: 2,
      multi_key_polling_index: 0,
      multi_key_mode: 'random',
    },
  })
}

type HarnessProps = {
  kind: 'balance' | 'multi-key' | 'tag'
  open: boolean
  channel?: Channel
  tag?: string
  onOpenChange: (open: boolean) => void
}

function DialogHarness(props: HarnessProps) {
  const { currentRow, setCurrentRow, setCurrentTag } = useChannels()
  useLayoutEffect(() => {
    setCurrentRow(props.channel ?? null)
    setCurrentTag(props.tag ?? null)
  }, [props.channel, props.tag, setCurrentRow, setCurrentTag])
  let content: ReactNode
  if (props.kind === 'balance') {
    content = (
      <BalanceQueryDialog open={props.open} onOpenChange={props.onOpenChange} />
    )
  } else if (props.kind === 'multi-key') {
    content = (
      <MultiKeyManageDialog
        open={props.open}
        onOpenChange={props.onOpenChange}
      />
    )
  } else {
    content = (
      <TagBatchEditDialog open={props.open} onOpenChange={props.onOpenChange} />
    )
  }
  return (
    <>
      <output aria-label='Selected channel balance'>
        {currentRow?.id}:{currentRow?.balance}
      </output>
      {content}
    </>
  )
}

function renderDialog(initial: Omit<HarnessProps, 'onOpenChange'>) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  const onOpenChange = vi.fn()
  let props: HarnessProps = { ...initial, onOpenChange }
  const content = () => (
    <QueryClientProvider client={client}>
      <ChannelsProvider>
        <DialogHarness {...props} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const view = render(content())
  return {
    client,
    onOpenChange,
    rerender: (next: Partial<HarnessProps>) => {
      props = { ...props, ...next }
      view.rerender(content())
    },
  }
}

function keyReply(index: number, reason: string, status = 3) {
  return {
    data: {
      success: true,
      data: {
        keys: [{ index, status, disabled_time: 1, reason }],
        total: 1,
        page: 1,
        page_size: 10,
        total_pages: 1,
        enabled_count: status === 1 ? 1 : 0,
        manual_disabled_count: status === 2 ? 1 : 0,
        auto_disabled_count: status === 3 ? 1 : 0,
      },
    },
  }
}

test('an old balance response cannot replace the new channel or finish its pending query', async () => {
  type Reply = { data: { success: boolean; balance: number } }
  const first = deferred<Reply>()
  const second = deferred<Reply>()
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel/update_balance/1') return first.promise
    if (url === '/api/channel/update_balance/2') return second.promise
    throw new Error(`Unexpected GET ${url}`)
  })
  const view = renderDialog({
    kind: 'balance',
    open: true,
    channel: channel(1),
  })
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Update Balance' }))
  view.rerender({ open: false, channel: channel(2) })
  view.rerender({ open: true })
  await user.click(screen.getByRole('button', { name: 'Update Balance' }))
  await act(async () => first.resolve({ data: { success: true, balance: 99 } }))
  expect(screen.getByLabelText('Selected channel balance')).toHaveTextContent(
    '2:0'
  )
  expect(screen.getByRole('button', { name: 'Querying...' })).toBeDisabled()
  await act(async () =>
    second.resolve({ data: { success: true, balance: 22 } })
  )
  await waitFor(() =>
    expect(screen.getByLabelText('Selected channel balance')).toHaveTextContent(
      '2:22'
    )
  )
  expect(screen.getByRole('button', { name: 'Update Balance' })).toBeEnabled()
})

test('reopening the same Codex channel starts a new read and ignores the old session result', async () => {
  type Reply = {
    data: { success: boolean; data: { email: string; plan_type: string } }
  }
  const first = deferred<Reply>()
  const second = deferred<Reply>()
  const get = vi
    .spyOn(api, 'get')
    .mockImplementationOnce(() => first.promise)
    .mockImplementationOnce(() => second.promise)
  const view = renderDialog({
    kind: 'balance',
    open: true,
    channel: channel(57, 57),
  })
  await waitFor(() => expect(get).toHaveBeenCalledTimes(1))
  view.rerender({ open: false })
  view.rerender({ open: true })
  await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
  await act(async () =>
    second.resolve({
      data: {
        success: true,
        data: { email: 'new-session@example.test', plan_type: 'team' },
      },
    })
  )
  expect(await screen.findByText('new-session@example.test')).toBeVisible()
  await act(async () =>
    first.resolve({
      data: {
        success: true,
        data: { email: 'old-session@example.test', plan_type: 'pro' },
      },
    })
  )
  expect(screen.getByText('new-session@example.test')).toBeVisible()
  expect(screen.queryByText('old-session@example.test')).not.toBeInTheDocument()
})

test('a late key-status read from the previous channel cannot replace the current key list', async () => {
  const first = deferred<ReturnType<typeof keyReply>>()
  const second = deferred<ReturnType<typeof keyReply>>()
  const post = vi.spyOn(api, 'post').mockImplementation(async (_url, body) => {
    return (body as { channel_id: number }).channel_id === 1
      ? first.promise
      : second.promise
  })
  const view = renderDialog({
    kind: 'multi-key',
    open: true,
    channel: channel(1),
  })
  await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
  view.rerender({ open: false, channel: channel(2) })
  view.rerender({ open: true })
  await waitFor(() => expect(post).toHaveBeenCalledTimes(2))
  await act(async () => second.resolve(keyReply(1, 'current-channel-key')))
  expect(await screen.findByText('current-channel-key')).toBeVisible()
  await act(async () => first.resolve(keyReply(8, 'previous-channel-key')))
  expect(screen.getByText('current-channel-key')).toBeVisible()
  expect(screen.queryByText('previous-channel-key')).not.toBeInTheDocument()
})

test('a slower previous key filter cannot overwrite the latest filter result', async () => {
  const manual = deferred<ReturnType<typeof keyReply>>()
  const automatic = deferred<ReturnType<typeof keyReply>>()
  vi.spyOn(api, 'post').mockImplementation(async (_url, body) => {
    const status = (body as { status?: number }).status
    if (status === 2) return manual.promise
    if (status === 3) return automatic.promise
    return keyReply(0, 'initial-key')
  })
  renderDialog({ kind: 'multi-key', open: true, channel: channel(1) })
  await screen.findByText('initial-key')
  const user = userEvent.setup()
  await user.click(screen.getAllByRole('combobox')[0])
  await user.click(screen.getByRole('option', { name: 'Manual Disabled' }))
  await user.click(screen.getAllByRole('combobox')[0])
  await user.click(screen.getByRole('option', { name: 'Auto Disabled' }))
  await act(async () => automatic.resolve(keyReply(2, 'automatic-current')))
  expect(await screen.findByText('automatic-current')).toBeVisible()
  await act(async () => manual.resolve(keyReply(1, 'manual-stale', 2)))
  expect(screen.getByText('automatic-current')).toBeVisible()
  expect(screen.queryByText('manual-stale')).not.toBeInTheDocument()
})

test('a previous tag read cannot overwrite the new tag draft and invalidation retains edits', async () => {
  type Reply = { data: { success: boolean; data: string } }
  const first = deferred<Reply>()
  vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (url === '/api/group/') {
      return { data: { success: true, data: ['default'] } }
    }
    if (url === '/api/channel/models') {
      return { data: { success: true, data: [] } }
    }
    if (url === '/api/channel/tag/models') {
      const params = config?.params as { tag?: string } | undefined
      if (params?.tag === 'first') return first.promise
      return { data: { success: true, data: 'current-model' } }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
  const view = renderDialog({ kind: 'tag', open: true, tag: 'first' })
  await waitFor(() =>
    expect(api.get).toHaveBeenCalledWith('/api/channel/tag/models', {
      params: { tag: 'first' },
    })
  )
  view.rerender({ open: false })
  view.rerender({ open: true, tag: 'second' })
  const models = await screen.findByLabelText('Models')
  expect(models).toHaveValue('current-model')
  fireEvent.change(models, { target: { value: 'current-draft' } })
  await act(async () =>
    view.client.invalidateQueries({ queryKey: ['channel-tag-models'] })
  )
  expect(screen.getByLabelText('Models')).toHaveValue('current-draft')
  await act(async () =>
    first.resolve({ data: { success: true, data: 'old-model' } })
  )
  expect(screen.getByLabelText('Models')).toHaveValue('current-draft')
  expect(screen.getByLabelText('Tag Name')).toHaveValue('second')
})

test('an old tag save cannot close the new session or clear its saving state and a current error retains the draft', async () => {
  type Reply = { data: { success: boolean; message?: string } }
  const first = deferred<Reply>()
  const second = deferred<Reply>()
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/group/') {
      return { data: { success: true, data: ['default'] } }
    }
    if (url === '/api/channel/models') {
      return { data: { success: true, data: [] } }
    }
    if (url === '/api/channel/tag/models') {
      return { data: { success: true, data: 'saved-model' } }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
  vi.spyOn(api, 'put')
    .mockImplementationOnce(() => first.promise)
    .mockImplementationOnce(() => second.promise)
  const errorToast = vi.spyOn(toast, 'error')
  const view = renderDialog({ kind: 'tag', open: true, tag: 'first' })
  const user = userEvent.setup()
  fireEvent.change(await screen.findByLabelText('Models'), {
    target: { value: 'first-draft' },
  })
  await user.click(screen.getByRole('button', { name: 'Save Changes' }))
  view.rerender({ open: false })
  view.rerender({ open: true, tag: 'second' })
  fireEvent.change(await screen.findByLabelText('Models'), {
    target: { value: 'second-draft' },
  })
  await user.click(screen.getByRole('button', { name: 'Save Changes' }))
  await act(async () => first.resolve({ data: { success: true } }))
  expect(view.onOpenChange).not.toHaveBeenCalled()
  expect(screen.getByRole('button', { name: 'Saving...' })).toBeDisabled()
  await act(async () =>
    second.resolve({ data: { success: false, message: 'Current save failed' } })
  )
  expect(screen.getByLabelText('Models')).toHaveValue('second-draft')
  expect(screen.getByRole('button', { name: 'Save Changes' })).toBeEnabled()
  expect(errorToast).toHaveBeenCalledTimes(1)
})
