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
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useEffect } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import type { TaskPluginOption } from '../../api'
import { channelSchema, type Channel } from '../../types'
import { ChannelsProvider, useChannels } from '../channels-provider'
import { ChannelTestDialog } from '../dialogs/channel-test-dialog'

const originalAuth = useAuthStore.getState().auth
const pluginOptions: TaskPluginOption[] = [
  {
    key: 'relay-x',
    name: 'Relay X',
    models: ['model-a'],
    provider: true,
    relayPaths: ['/v1/responses', '/v1/messages'],
  },
]

function OpenDialog(props: { channel: Channel }) {
  const { setCurrentRow } = useChannels()
  useEffect(() => {
    setCurrentRow(props.channel)
  }, [props.channel, setCurrentRow])
  return <ChannelTestDialog open onOpenChange={() => {}} />
}

function channel(type: number, setting = '') {
  return channelSchema.parse({
    id: 9,
    name: 'Test channel',
    type,
    key: '',
    status: 1,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    models: 'model-a',
    setting,
  })
}

beforeEach(() => {
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: { id: 1, username: 'root', role: ROLE.SUPER_ADMIN },
    },
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/task_plugin_options') {
      return { data: { success: true, data: pluginOptions } }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
})

afterEach(() => {
  cleanup()
  useAuthStore.setState({ auth: originalAuth })
  vi.restoreAllMocks()
})

async function endpointOptions() {
  const user = userEvent.setup()
  await user.click(
    await screen.findByRole('combobox', { name: 'Endpoint Type' })
  )
  return within(await screen.findByRole('listbox'))
    .getAllByRole('option')
    .map((option) => option.textContent)
}

test('a plugin channel offers only the endpoints its plugin relays', async () => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog channel={channel(61, '{"task_plugin_key":"relay-x"}')} />
      </ChannelsProvider>
    </QueryClientProvider>
  )

  await vi.waitFor(() =>
    expect(api.get).toHaveBeenCalledWith('/api/task_plugin_options')
  )
  expect(await endpointOptions()).toEqual([
    'Auto detect (default)',
    'OpenAI Responses (/v1/responses)',
    'Anthropic (/v1/messages)',
  ])
})

test('a built-in channel offers every endpoint', async () => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog channel={channel(1)} />
      </ChannelsProvider>
    </QueryClientProvider>
  )

  const options = await endpointOptions()
  expect(options).toHaveLength(9)
  expect(options).toContain('OpenAI (/v1/chat/completions)')
  expect(api.get).not.toHaveBeenCalledWith('/api/task_plugin_options')
})

function TestDialogTrigger() {
  const { open, setOpen, setCurrentRow } = useChannels()
  return (
    <>
      <button
        type='button'
        onClick={() => {
          setCurrentRow(channel(1))
          setOpen('test-channel')
        }}
      >
        Open channel test
      </button>
      <ChannelTestDialog
        open={open === 'test-channel'}
        onOpenChange={(next) => !next && setOpen(null)}
      />
    </>
  )
}

async function focusedEndpoint() {
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <TestDialogTrigger />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const trigger = screen.getByRole('button', { name: 'Open channel test' })
  await user.click(trigger)
  const input = await screen.findByRole<HTMLInputElement>('combobox', {
    name: 'Endpoint Type',
  })
  await vi.waitFor(() => expect(input).toHaveFocus())
  expect(input).toHaveAttribute('aria-expanded', 'false')
  expect(input).toHaveValue('Auto detect (default)')
  return { user, input, trigger }
}

test.each([false, true])(
  'Escape closes the innermost surface and restores focus (expanded: %s)',
  async (expanded) => {
    const { user, input, trigger } = await focusedEndpoint()
    if (expanded) {
      await user.keyboard('{ArrowDown}')
      await screen.findByRole('listbox')
      expect(input).toHaveAttribute('aria-expanded', 'true')
      await user.keyboard('{Escape}')
      expect(input).toHaveAttribute('aria-expanded', 'false')
      expect(input).toHaveValue('Auto detect (default)')
      expect(input).toHaveFocus()
      expect(screen.getByRole('dialog')).toBeVisible()
    }
    await user.keyboard('{Escape}')
    await vi.waitFor(() => {
      expect(trigger).toHaveFocus()
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    })
    expect(api.get).not.toHaveBeenCalled()
  }
)

test.each(['type', 'paste', 'arrow', 'select-all'])(
  'starts a new endpoint search from the focused label: %s',
  async (mode) => {
    const { user, input, trigger } = await focusedEndpoint()
    if (mode === 'arrow') await user.keyboard('{ArrowDown}')
    if (mode === 'select-all') await user.keyboard('{Control>}a{/Control}')
    if (mode === 'paste') await user.paste('OpenAI')
    else await user.keyboard('OpenAI')
    expect(input).toHaveValue('OpenAI')
    await vi.waitFor(() =>
      expect(
        within(screen.getByRole('listbox')).getAllByRole('option')
      ).toHaveLength(3)
    )
    await user.keyboard('{Escape}')
    expect(input).toHaveValue('Auto detect (default)')
    expect(input).toHaveFocus()
    expect(input).toHaveAttribute('aria-expanded', 'false')

    await user.keyboard('Anthropic')
    expect(input).toHaveValue('Anthropic')
    await screen.findByRole('option', { name: 'Anthropic (/v1/messages)' })
    await user.keyboard('{Escape}{Escape}')
    await vi.waitFor(() => expect(trigger).toHaveFocus())
    expect(api.get).not.toHaveBeenCalled()
  }
)

test.each(['Backspace', 'Delete'])(
  'typing after %s replaces a closed, fully selected endpoint label',
  async (key) => {
    const { user, input, trigger } = await focusedEndpoint()
    const selected = 'OpenAI Responses (/v1/responses)'
    const erase = `{${key}}`
    await user.keyboard(erase)
    expect(input).toHaveValue('Auto detect (default)')
    expect(input.selectionStart).toBe(0)
    expect(input.selectionEnd).toBe(input.value.length)
    await user.keyboard('OpenAI')
    expect(input).toHaveValue('OpenAI')
    await vi.waitFor(() =>
      expect(
        within(screen.getByRole('listbox'))
          .getAllByRole('option')
          .map((option) => option.textContent)
      ).toEqual([
        'OpenAI (/v1/chat/completions)',
        selected,
        'OpenAI Response Compaction (/v1/responses/compact)',
      ])
    )
    await user.click(screen.getByRole('option', { name: selected }))
    await vi.waitFor(() => expect(input).toHaveValue(selected))
    await user.keyboard('{ArrowDown}{Escape}')
    expect(input).toHaveAttribute('aria-expanded', 'false')
    await user.keyboard(`${erase}${erase}Anthropic`)
    expect(input).toHaveValue('Anthropic')
    await screen.findByRole('option', { name: 'Anthropic (/v1/messages)' })
    await user.keyboard('{Escape}')
    expect(input).toHaveValue(selected)
    await user.keyboard('{Escape}')
    await vi.waitFor(() => expect(trigger).toHaveFocus())
    expect(api.get).not.toHaveBeenCalled()
  }
)

test('does not intercept edits outside an erasable closed full selection', async () => {
  const { input, user } = await focusedEndpoint()
  const before = (init: InputEventInit = {}) =>
    fireEvent(
      input,
      new InputEvent('beforeinput', {
        bubbles: true,
        cancelable: true,
        inputType: 'deleteContentBackward',
        ...init,
      })
    )
  expect(before({ cancelable: false })).toBe(true)
  expect(before({ inputType: 'deleteByCut' })).toBe(true)
  expect(before({ inputType: 'insertFromPaste' })).toBe(true)
  expect(before({ isComposing: true })).toBe(true)
  const canceled = new InputEvent('beforeinput', {
    bubbles: true,
    cancelable: true,
    inputType: 'deleteContentForward',
  })
  canceled.preventDefault()
  const prevent = vi.spyOn(canceled, 'preventDefault')
  fireEvent(input, canceled)
  expect(prevent).not.toHaveBeenCalled()
  fireEvent.compositionStart(input)
  expect(before()).toBe(true)
  fireEvent.compositionEnd(input)
  input.readOnly = true
  expect(before()).toBe(true)
  input.readOnly = false
  input.disabled = true
  expect(before()).toBe(true)
  input.disabled = false
  input.focus()
  input.setSelectionRange(1, input.value.length, 'backward')
  expect(before()).toBe(true)
  input.setSelectionRange(2, 2)
  expect(before()).toBe(true)
  expect(input.selectionStart).toBe(2)
  input.select()
  await user.keyboard('OpenAI')
  expect(input).toHaveAttribute('aria-expanded', 'true')
  input.select()
  await user.keyboard('{Delete}')
  expect(input).toHaveValue('')
  expect(api.get).not.toHaveBeenCalled()
})

test('filtering never replaces a committed endpoint on Escape or blur', async () => {
  const { user, input } = await focusedEndpoint()
  const selected = 'Anthropic (/v1/messages)'
  await user.click(input)
  await user.click(await screen.findByRole('option', { name: selected }))
  await vi.waitFor(() => expect(input).toHaveValue(selected))
  expect(input).toHaveFocus()

  await user.keyboard('OpenAI')
  expect(input).toHaveValue('OpenAI')
  await user.keyboard('{Escape}')
  expect(input).toHaveValue(selected)
  await user.keyboard('Gemini')
  expect(input).toHaveValue('Gemini')
  await user.keyboard('{Escape}')
  await user.tab()
  expect(input).toHaveValue(selected)
  expect(input).not.toHaveFocus()
  expect(api.get).not.toHaveBeenCalled()
})

test('leaves endpoint composition and the live filter under native control', async () => {
  const { input, user } = await focusedEndpoint()
  expect(input.selectionStart).toBe(0)
  expect(input.selectionEnd).toBe(input.value.length)
  fireEvent.compositionStart(input)
  fireEvent.input(input, {
    target: { value: 'Open' },
    inputType: 'insertCompositionText',
    data: 'Open',
    isComposing: true,
  })
  expect(input).toHaveValue('Open')
  fireEvent.compositionEnd(input, { data: 'Open' })
  await user.keyboard('AI')
  expect(input).toHaveValue('OpenAI')
  await vi.waitFor(() =>
    expect(
      within(screen.getByRole('listbox')).getAllByRole('option')
    ).toHaveLength(3)
  )
  await user.keyboard('{Escape}')
  expect(input).toHaveValue('Auto detect (default)')
  expect(api.get).not.toHaveBeenCalled()
})
