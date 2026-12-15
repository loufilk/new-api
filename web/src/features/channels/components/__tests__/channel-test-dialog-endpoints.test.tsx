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
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useEffect } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { createAppQueryClient } from '@/lib/query-client'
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

const optionsKey = ['task-plugin-options']
const responses = 'OpenAI Responses (/v1/responses)'
const auto = 'Auto detect (default)'
const pluginSetting = '{"task_plugin_key":"relay-x"}'
const single = () => screen.getByRole('button', { name: 'Test Connection' })
const batch = () => screen.getByRole('button', { name: 'Test all 1 models' })

async function pluginDialog({
  cached = false,
  setting = pluginSetting,
  models = 'model-a',
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } }),
} = {}) {
  const user = userEvent.setup()
  if (cached) client.setQueryData(optionsKey, pluginOptions)
  render(
    <QueryClientProvider client={client}>
      <ChannelsProvider>
        <OpenDialog channel={{ ...channel(61, setting), models }} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const input = await screen.findByRole<HTMLInputElement>('combobox', {
    name: 'Endpoint Type',
  })
  return { user, input, client }
}

function holdMetadata() {
  let release!: (value: TaskPluginOption[]) => void
  const pending = new Promise<TaskPluginOption[]>((resolve) => {
    release = resolve
  })
  vi.mocked(api.get).mockImplementationOnce(async (url) => {
    if (url !== '/api/task_plugin_options') {
      throw new Error(`Unexpected GET ${url}`)
    }
    return { data: { success: true, data: await pending } }
  })
  return release
}

test('pending metadata offers no override and resolves inside the live search', async () => {
  const release = holdMetadata()
  const { input, user } = await pluginDialog()
  await screen.findByText('Loading plugins...')
  await user.click(input)
  expect(screen.getAllByRole('option').map((item) => item.textContent)).toEqual(
    [auto]
  )
  await user.keyboard('OpenAI')
  expect(input).toHaveValue('OpenAI')
  await vi.waitFor(() =>
    expect(screen.queryByRole('option')).not.toBeInTheDocument()
  )
  release(pluginOptions)
  await screen.findByRole('option', { name: responses })
  expect(screen.getAllByRole('option')).toHaveLength(1)
  expect(input).toHaveFocus()
  expect(input).toHaveValue('OpenAI')
  await user.keyboard('{Escape}')
  expect(input).toHaveValue(auto)
  expect(api.get).toHaveBeenCalledTimes(1)
})

test.each([
  {
    reason: 'empty task routes',
    items: [
      { ...pluginOptions[0], task: true, provider: false, relayPaths: [] },
    ],
    hint: 'Not declared by this plugin',
  },
  { reason: 'missing key', items: [], hint: 'Information unavailable' },
  {
    reason: 'null routes',
    items: [{ ...pluginOptions[0], relayPaths: null }],
    hint: 'Information unavailable',
  },
  {
    reason: 'invalid routes',
    items: [{ ...pluginOptions[0], relayPaths: ['/v1/responses', 1] }],
    hint: 'Information unavailable',
  },
  {
    reason: 'duplicate binding',
    items: [...pluginOptions, ...pluginOptions],
    hint: 'Information unavailable',
  },
  {
    reason: 'non-provider',
    items: [{ ...pluginOptions[0], provider: false }],
    hint: 'Information unavailable',
  },
  { reason: 'error', items: null, hint: 'Failed to load plugins' },
])('does not infer plugin endpoints from $reason', async ({ items, hint }) => {
  if (items) {
    vi.mocked(api.get).mockResolvedValueOnce({
      data: { success: true, data: items },
    })
  } else {
    vi.mocked(api.get).mockRejectedValueOnce(new Error('unavailable'))
  }
  await pluginDialog()
  await screen.findByText(hint)
  expect(await endpointOptions()).toEqual([auto])
  expect(api.get).toHaveBeenCalledTimes(1)
})

function operateWithoutBind() {
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: {
        id: 2,
        username: 'operator',
        role: ROLE.ADMIN,
        permissions: {
          admin_permissions: { channel: { read: true, operate: true } },
        },
      },
    },
  })
}

test.each([true, false])(
  'never reads cached routes or fetches without a usable binding (operator: %s)',
  async (operator) => {
    if (operator) operateWithoutBind()
    await pluginDialog({
      cached: true,
      setting: operator ? pluginSetting : '{}',
    })
    await screen.findByText(
      operator ? /Required permission: Bind task plugins/ : 'Not configured'
    )
    expect(await endpointOptions()).toEqual([auto])
    expect(api.get).not.toHaveBeenCalled()
  }
)

test('preserves a valid override through pending and failed refreshes without dispatching', async () => {
  const { client, user, input } = await pluginDialog({ cached: true })
  await user.click(input)
  await user.click(await screen.findByRole('option', { name: responses }))
  const release = holdMetadata()
  const refreshing = client.invalidateQueries({ queryKey: optionsKey })
  await screen.findByText('Loading plugins...')
  expect(input).toHaveValue(responses)
  expect(single()).toBeDisabled()
  expect(batch()).toBeDisabled()
  release(pluginOptions)
  await refreshing
  await vi.waitFor(() => expect(single()).toBeEnabled())
  expect(input).toHaveValue(responses)

  vi.mocked(api.get).mockResolvedValueOnce({
    data: { success: false, message: 'unavailable' },
  })
  await client.invalidateQueries({ queryKey: optionsKey })
  await screen.findByText('Failed to load plugins')
  expect(input).toHaveValue(responses)
  expect(single()).toBeDisabled()
  expect(batch()).toBeDisabled()
  fireEvent.click(single())
  fireEvent.click(batch())
  expect(api.get).toHaveBeenCalledTimes(2)
  const restored = holdMetadata()
  await user.click(screen.getByRole('button', { name: 'Endpoints: Retry' }))
  await screen.findByText('Loading plugins...')
  expect(input).toHaveValue(responses)
  expect(single()).toBeDisabled()
  expect(batch()).toBeDisabled()
  expect(api.get).toHaveBeenCalledTimes(3)
  restored(pluginOptions)
  await vi.waitFor(() => expect(single()).toBeEnabled())
  expect(input).toHaveValue(responses)
  expect(batch()).toBeEnabled()
  expect(
    screen.queryByRole('button', { name: 'Endpoints: Retry' })
  ).not.toBeInTheDocument()
})

test('the dialog retries a 503 once without re-entry or channel operations', async () => {
  const redirect = vi.fn()
  const client = createAppQueryClient(redirect)
  client.setQueryDefaults(optionsKey, { retryDelay: 0 })
  const get = vi
    .mocked(api.get)
    .mockRejectedValue({ response: { status: 503 } })
  const { user, input } = await pluginDialog({ client })
  const retry = await screen.findByRole('button', { name: 'Endpoints: Retry' })
  const initial = get.mock.calls.length
  const release = holdMetadata()
  await user.click(retry)
  await screen.findByText('Loading plugins...')
  expect(retry).toBeDisabled()
  fireEvent.click(retry)
  expect(get).toHaveBeenCalledTimes(initial + 1)
  release(pluginOptions)
  await vi.waitFor(() => expect(retry).not.toBeInTheDocument())
  expect(input).toHaveValue(auto)
  expect(await endpointOptions()).toEqual([
    auto,
    responses,
    'Anthropic (/v1/messages)',
  ])
  expect(redirect).not.toHaveBeenCalled()
  expect(
    get.mock.calls.every(([url]) => url === '/api/task_plugin_options')
  ).toBe(true)
})

test('a role change before retry cannot issue a plugin read', async () => {
  vi.mocked(api.get).mockRejectedValueOnce({ response: { status: 503 } })
  await pluginDialog()
  const retry = await screen.findByRole('button', { name: 'Endpoints: Retry' })
  act(() => {
    operateWithoutBind()
    fireEvent.click(retry)
  })
  await screen.findByText(/Required permission: Bind task plugins/)
  expect(retry).not.toBeInTheDocument()
  expect(api.get).toHaveBeenCalledTimes(1)
})

test.each([401, 403, 500])(
  'does not replace the app policy for HTTP %i',
  async (status) => {
    const redirect = vi.fn()
    const client = createAppQueryClient(redirect)
    client.setQueryDefaults(optionsKey, { retryDelay: 0 })
    vi.mocked(api.get).mockRejectedValue({ response: { status } })
    await pluginDialog({ client })
    await screen.findByText('Failed to load plugins')
    expect(
      screen.queryByRole('button', { name: 'Endpoints: Retry' })
    ).not.toBeInTheDocument()
    expect(redirect).toHaveBeenCalledTimes(status === 500 ? 1 : 0)
  }
)

test('a revoked override requires an explicit choice, including on Escape', async () => {
  const { client, input, user } = await pluginDialog({ cached: true })
  await user.click(input)
  await user.click(await screen.findByRole('option', { name: responses }))
  act(() => {
    client.setQueryData(optionsKey, [
      { ...pluginOptions[0], relayPaths: ['/v1/messages'] },
    ])
    fireEvent.click(single())
  })
  await screen.findByText(/Unavailable\. Select an option/)
  expect(input).toHaveAttribute('aria-invalid', 'true')
  expect(single()).toBeDisabled()
  expect(batch()).toBeDisabled()
  expect(await endpointOptions()).toEqual([auto, 'Anthropic (/v1/messages)'])
  await user.keyboard('{Escape}')
  expect(input).toHaveValue('')
  expect(single()).toBeDisabled()
  expect(api.get).not.toHaveBeenCalled()
  await user.click(input)
  await user.click(await screen.findByRole('option', { name: auto }))
  expect(single()).toBeEnabled()
  vi.mocked(api.get).mockResolvedValueOnce({
    data: { success: true, time: 0.1 },
  })
  await user.click(single())
  expect(api.get).toHaveBeenCalledTimes(1)
  const [url, config] = vi.mocked(api.get).mock.calls[0]
  expect(url).toBe('/api/channel/test/9')
  expect(config?.params).toStrictEqual({ model: 'model-a' })
})

test('does not dispatch or mark an untested model failed after the first batch loses its route', async () => {
  const { client, user, input } = await pluginDialog({
    cached: true,
    models: 'a,b,c,d,e,f',
  })
  await user.click(input)
  await user.click(await screen.findByRole('option', { name: responses }))
  const get = vi.mocked(api.get)
  get.mockImplementation(async () => {
    if (get.mock.calls.length === 5) {
      client.setQueryData(optionsKey, [{ ...pluginOptions[0], relayPaths: [] }])
    }
    return { data: { success: true, time: 0.1 } }
  })
  await user.click(screen.getByRole('button', { name: 'Test all 6 models' }))
  await screen.findByRole('button', { name: 'Select successful models (5)' })
  expect(get).toHaveBeenCalledTimes(5)
  for (const [url, config] of get.mock.calls) {
    expect(url).toBe('/api/channel/test/9')
    expect(config?.params).toMatchObject({ endpoint_type: 'openai-response' })
  }
  expect(
    screen.queryByRole('button', { name: /Delete failed models/ })
  ).not.toBeInTheDocument()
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
