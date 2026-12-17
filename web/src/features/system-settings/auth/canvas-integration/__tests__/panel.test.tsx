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
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { afterEach, expect, test, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { SettingsPageFrame } from '@/features/system-settings/components/settings-page'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { CanvasIntegrationPanel } from '..'
import type { CanvasIntegrationConfig, CanvasIntegrationUpdate } from '../api'

const initial: CanvasIntegrationConfig = {
  edit_revision: 'a'.repeat(64),
  enabled: true,
  site_url: 'https://canvas.example.com',
  redirect_uris: ['https://canvas.example.com/api/auth/callback'],
  allowed_groups: [],
  canvas_groups: ['video'],
  token_name: 'Canvas Studio',
  code_ttl_seconds: 120,
  secret_configured: true,
  secret_slots: 1,
  configuration_source: 'database',
  status: 'ready',
  missing_fields: [],
  suggested_redirect_uri: 'https://canvas.example.com/api/auth/callback',
  authorize_path: '/canvas-link',
  exchange_path: '/api/canvas-link/exchange',
  text_token_enabled: true,
  text_token_name: '万川画布·文本',
  text_models: ['claude-opus-5-5', 'gpt-6.2-sol'],
}
const clients: QueryClient[] = []

function renderPanel(config: unknown = initial, role = 100) {
  useAuthStore.getState().auth.setUser({ id: 7, username: 'qa-owner', role })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  })
  clients.push(client)
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValue({ data: { success: true, data: config } })
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <SettingsPageFrame title='Canvas subsite'>
          <CanvasIntegrationPanel />
        </SettingsPageFrame>
      </TooltipProvider>
    </QueryClientProvider>
  )
  return { client, get, user: userEvent.setup() }
}

afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

test.each([1, 10])(
  'role %i cannot load integration settings or secret actions',
  (role) => {
    const { get } = renderPanel(initial, role)
    expect(get).not.toHaveBeenCalled()
    expect(screen.getByText('Permission denied')).toBeInTheDocument()
    expect(screen.queryByLabelText('Shared secret')).not.toBeInTheDocument()
  }
)

test('canvas-only groups load and submit as an ordered list', async () => {
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true, data: initial } })
  const { user } = renderPanel()
  await user.click(
    await screen.findByRole('button', { name: 'Advanced settings' })
  )
  const groups = screen.getByLabelText('Canvas-only groups')
  expect(groups).toHaveAccessibleDescription()
  expect(groups).toHaveValue('video')
  await user.clear(groups)
  await user.type(groups, 'film{enter}studio')
  await user.click(screen.getByRole('button', { name: /Save/ }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/option/canvas-link/edit',
      expect.objectContaining({ canvas_groups: ['film', 'studio'] }),
      expect.any(Object)
    )
  )
})

test('rotation preserves edited addresses and keeps the one-time secret out of shared caches', async () => {
  const secret = 'qa-only-generated-canvas-secret-0123456789'
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: {
        secret,
        config: { ...initial, edit_revision: 'b'.repeat(64), secret_slots: 2 },
      },
    },
  })
  const put = vi.spyOn(api, 'put').mockImplementation(async (_url, values) => ({
    data: {
      success: true,
      data: {
        ...initial,
        ...(values as CanvasIntegrationUpdate),
        secret_slots: 2,
      },
    },
  }))
  const { client, user } = renderPanel()
  const website = await screen.findByLabelText('Canvas website')
  await user.clear(website)
  await user.type(website, 'https://draft.example.com')
  await user.click(screen.getByRole('button', { name: 'Rotate secret' }))
  const confirm = await screen.findByRole('alertdialog')
  await user.click(
    within(confirm).getByRole('button', { name: 'Generate secret' })
  )
  expect(await screen.findByText(secret)).toBeVisible()
  expect(post).toHaveBeenCalledWith(
    '/api/option/canvas-link/edit/rotate-secret',
    { edit_revision: initial.edit_revision, keep_previous: true },
    expect.any(Object)
  )
  expect(website).toHaveValue('https://draft.example.com')
  expect(
    JSON.stringify(
      client
        .getQueryCache()
        .getAll()
        .map((query) => query.state.data)
    )
  ).not.toContain(secret)
  expect(JSON.stringify(client.getMutationCache().getAll())).not.toContain(
    secret
  )
  await user.click(screen.getByRole('button', { name: 'Done' }))
  await user.click(screen.getByRole('button', { name: /Save/ }))
  await waitFor(() => expect(put).toHaveBeenCalled())
  expect(put).toHaveBeenCalledWith(
    '/api/option/canvas-link/edit',
    expect.objectContaining({
      edit_revision: 'b'.repeat(64),
      site_url: 'https://draft.example.com',
      redirect_uris: ['https://draft.example.com/api/auth/callback'],
      secret: undefined,
    }),
    expect.any(Object)
  )
})

test('retiring the previous secret preserves a dirty token name and sends only the revision and retirement flag', async () => {
  const put = vi.spyOn(api, 'put').mockResolvedValue({
    data: { success: true, data: { ...initial, secret_slots: 1 } },
  })
  const post = vi.spyOn(api, 'post')
  const { user } = renderPanel({ ...initial, secret_slots: 2 })
  const name = await screen.findByLabelText('Canvas API key name')
  await user.clear(name)
  await user.type(name, 'Draft name')
  await user.click(
    screen.getByRole('button', { name: 'Deactivate previous secret' })
  )
  const confirm = await screen.findByRole('alertdialog')
  await user.click(
    within(confirm).getByRole('button', { name: 'Deactivate previous secret' })
  )
  await waitFor(() =>
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  )
  expect(put).toHaveBeenCalledWith(
    '/api/option/canvas-link/edit',
    { edit_revision: initial.edit_revision, remove_previous_secret: true },
    expect.any(Object)
  )
  expect(post).not.toHaveBeenCalled()
  expect(name).toHaveValue('Draft name')
  expect(
    screen.queryByRole('button', { name: 'Deactivate previous secret' })
  ).not.toBeInTheDocument()
})

test('saved secret input stays empty and only the Canvas settings are fetched', async () => {
  const { get } = renderPanel()
  expect(await screen.findByLabelText('Shared secret')).toHaveValue('')
  expect(get).toHaveBeenCalledWith(
    '/api/option/canvas-link',
    expect.any(Object)
  )
  expect(get.mock.calls.every(([url]) => url !== '/api/option')).toBe(true)
})

test('disabling Canvas explains the impact on existing members and updates the status after saving', async () => {
  const put = vi.spyOn(api, 'put').mockResolvedValue({
    data: {
      success: true,
      data: { ...initial, enabled: false, status: 'disabled' },
    },
  })
  const { user } = renderPanel()
  const toggle = await screen.findByRole('switch', {
    name: 'Enable account linking and Canvas-only groups',
  })
  expect(toggle).toBeChecked()
  expect(toggle).toHaveAccessibleDescription(
    /existing members.*API keys.*submitted tasks.*download results/i
  )
  await user.click(toggle)
  expect(screen.getByText('Canvas integration enabled')).toBeVisible()
  await user.click(screen.getByRole('button', { name: /Save/ }))
  expect(
    await screen.findByText('Account linking and Canvas-only groups disabled')
  ).toBeVisible()
  expect(put).toHaveBeenCalledWith(
    '/api/option/canvas-link/edit',
    expect.objectContaining({ enabled: false, canvas_groups: ['video'] }),
    expect.any(Object)
  )
  expect(toggle).not.toBeChecked()
})

test('text key settings load saved values and save a cleaned model list', async () => {
  const put = vi.spyOn(api, 'put').mockImplementation(async (_url, values) => ({
    data: {
      success: true,
      data: { ...initial, ...(values as CanvasIntegrationUpdate) },
    },
  }))
  const { user } = renderPanel()
  const models = await screen.findByLabelText('Text models')
  expect(models).toHaveValue('claude-opus-5-5\ngpt-6.2-sol')
  expect(screen.getByLabelText('Text API key name')).toHaveValue(
    '万川画布·文本'
  )
  expect(
    screen.getByRole('switch', { name: 'Also create a text API key' })
  ).toBeChecked()

  await user.clear(models)
  await user.type(
    models,
    ' deepseek-v4-pro \n\ngemini-4-argon\ndeepseek-v4-pro'
  )
  await user.click(screen.getByRole('button', { name: /Save/ }))
  await waitFor(() => expect(put).toHaveBeenCalled())
  expect(put).toHaveBeenCalledWith(
    '/api/option/canvas-link/edit',
    expect.objectContaining({
      text_token_enabled: true,
      text_token_name: '万川画布·文本',
      text_models: ['deepseek-v4-pro', 'gemini-4-argon'],
    }),
    expect.any(Object)
  )
})

test.each([
  ['an empty list while enabled', '', 'Enter at least one text model.'],
  [
    'a model name with a comma',
    'a,b',
    'Enter up to 50 model names without commas, each up to 128 characters.',
  ],
])(
  'text key settings reject %s without saving',
  async (_name, value, message) => {
    const put = vi.spyOn(api, 'put')
    const { user } = renderPanel()
    const models = await screen.findByLabelText('Text models')
    await user.clear(models)
    if (value) await user.type(models, value)
    await user.click(screen.getByRole('button', { name: /Save/ }))
    expect(await screen.findByText(message)).toBeVisible()
    expect(models).toHaveAttribute('aria-invalid', 'true')
    expect(put).not.toHaveBeenCalled()
  }
)

test('turning the text key off allows an empty model list', async () => {
  const put = vi.spyOn(api, 'put').mockImplementation(async (_url, values) => ({
    data: {
      success: true,
      data: { ...initial, ...(values as CanvasIntegrationUpdate) },
    },
  }))
  const { user } = renderPanel()
  const models = await screen.findByLabelText('Text models')
  await user.click(
    screen.getByRole('switch', { name: 'Also create a text API key' })
  )
  await user.clear(models)
  await user.click(screen.getByRole('button', { name: /Save/ }))
  await waitFor(() => expect(put).toHaveBeenCalled())
  expect(put).toHaveBeenCalledWith(
    '/api/option/canvas-link/edit',
    expect.objectContaining({ text_token_enabled: false, text_models: [] }),
    expect.any(Object)
  )
})

test.each([
  [0, 'success'],
  [2, 'warning'],
] as const)(
  'turning the text key off with %i undeleted text keys reports %s',
  async (pending, kind) => {
    const success = vi.spyOn(toast, 'success').mockReturnValue(1)
    const warning = vi.spyOn(toast, 'warning').mockReturnValue(1)
    vi.spyOn(api, 'put').mockImplementation(async (_url, values) => ({
      data: {
        success: true,
        data: {
          ...initial,
          ...(values as CanvasIntegrationUpdate),
          text_tokens_pending_revocation: pending || undefined,
          revocation_revision: pending ? 'd'.repeat(64) : undefined,
        },
      },
    }))
    const { user } = renderPanel()
    await screen.findByLabelText('Text models')
    await user.click(
      screen.getByRole('switch', { name: 'Also create a text API key' })
    )
    await user.click(screen.getByRole('button', { name: /Save/ }))
    const shown = kind === 'warning' ? warning : success
    await waitFor(() => expect(shown).toHaveBeenCalledTimes(1))
    expect(kind === 'warning' ? success : warning).not.toHaveBeenCalled()
    if (kind === 'warning') {
      expect(warning).toHaveBeenCalledWith(
        'Settings saved, but some issued text API keys could not be deleted yet. Save again to retry.'
      )
    }
  }
)

test('a background result cannot rebase the open editor; a 409 keeps the draft', async () => {
  const put = vi.spyOn(api, 'put').mockRejectedValue({
    response: { status: 409, data: { code: 'CANVAS_LINK_CONFIG_CHANGED' } },
  })
  const { user, client } = renderPanel()
  const name = await screen.findByLabelText('Canvas API key name')
  await user.clear(name)
  await user.type(name, 'Draft title')
  await act(async () => {
    client.setQueriesData(
      { queryKey: ['canvas-integration', 7] },
      {
        ...initial,
        edit_revision: 'b'.repeat(64),
        token_name: 'Another editor',
      }
    )
  })
  const save = screen.getByRole('button', { name: /Save/ })
  await user.click(save)
  expect(
    await screen.findByText(/avoid overwriting another administrator/)
  ).toBeVisible()
  expect(put).toHaveBeenCalledWith(
    '/api/option/canvas-link/edit',
    expect.objectContaining({
      edit_revision: initial.edit_revision,
      token_name: 'Draft title',
    }),
    expect.objectContaining({ singleUseAuthorization: true })
  )
  expect(name).toHaveValue('Draft title')
  expect(save).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Rotate secret' })).toBeDisabled()
  expect(put).toHaveBeenCalledTimes(1)
})

test.each([1, -1])(
  'pending revocation (%i) requires an explicit confirmation, not a draft rewrite',
  async (pending) => {
    const disabled = { ...initial, text_token_enabled: false }
    const put = vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: true, data: disabled },
    })
    const retry = 'd'.repeat(64)
    const { user } = renderPanel({
      ...disabled,
      text_tokens_pending_revocation: pending,
      revocation_revision: retry,
    })
    await screen.findByLabelText('Canvas website')
    const save = screen.getByRole('button', { name: /Save/ })
    expect(save).toBeEnabled()
    await user.click(save)
    const dialog = await screen.findByRole('alertdialog')
    expect(put).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Retry' }))
    await waitFor(() =>
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    )
    expect(put).toHaveBeenCalledWith(
      '/api/option/canvas-link/edit',
      {
        edit_revision: initial.edit_revision,
        retry_revocation: retry,
      },
      expect.objectContaining({ skipAuthRefresh: true })
    )
    expect(put).toHaveBeenCalledTimes(1)
    expect(save).toBeDisabled()
  }
)

test('a disabled revision that was not confirmed cannot be changed', async () => {
  const { user } = renderPanel({
    ...initial,
    text_token_enabled: false,
    text_tokens_pending_revocation: -1,
  })
  await user.type(await screen.findByLabelText('Canvas API key name'), ' draft')
  expect(screen.getByRole('button', { name: /Save/ })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Rotate secret' })).toBeDisabled()
})

test('a legacy name collision is a read-only diagnostic and never opens the form', async () => {
  const put = vi.spyOn(api, 'put')
  renderPanel({
    validation_code: 'LEGACY_TOKEN_NAME_CONFLICT',
    validation_error: 'private input',
  })
  expect(await screen.findByText('Configuration incomplete')).toBeVisible()
  expect(
    screen.getByText('Use a different name from the Canvas API key.')
  ).toBeVisible()
  expect(screen.queryByLabelText('Shared secret')).not.toBeInTheDocument()
  expect(screen.queryByText('private input')).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /Save/ })).not.toBeInTheDocument()
  expect(put).not.toHaveBeenCalled()
})

test('a pre-revision server cannot offer a writable editor', async () => {
  renderPanel({ ...initial, edit_revision: undefined })
  expect(await screen.findByRole('button', { name: 'Retry' })).toBeVisible()
  expect(screen.queryByLabelText('Shared secret')).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /Save/ })).not.toBeInTheDocument()
})
