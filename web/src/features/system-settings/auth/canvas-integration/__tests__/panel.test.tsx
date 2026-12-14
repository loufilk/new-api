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
import {
  canvasWriteIssue,
  type CanvasIntegrationConfig,
  type CanvasIntegrationUpdate,
} from '../api'

const initial: CanvasIntegrationConfig = {
  enabled: true,
  site_url: 'https://canvas.example.com',
  redirect_uris: ['https://canvas.example.com/api/auth/callback'],
  allowed_groups: [],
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

function renderPanel(config = initial, role = 100) {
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

test('rotation preserves edited addresses and keeps the one-time secret out of shared caches', async () => {
  const secret = 'qa-only-generated-canvas-secret-0123456789'
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: { secret, config: { ...initial, secret_slots: 2 } },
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
    '/api/option/canvas-link/rotate-secret',
    { keep_previous: true },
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
    '/api/option/canvas-link',
    expect.objectContaining({
      site_url: 'https://draft.example.com',
      redirect_uris: ['https://draft.example.com/api/auth/callback'],
      secret: undefined,
    }),
    expect.any(Object)
  )
})

test('retiring the previous secret preserves a dirty token name and sends only the retirement flag', async () => {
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
    '/api/option/canvas-link',
    { remove_previous_secret: true },
    expect.any(Object)
  )
  expect(post).not.toHaveBeenCalled()
  expect(name).toHaveValue('Draft name')
  expect(
    screen.queryByRole('button', { name: 'Deactivate previous secret' })
  ).not.toBeInTheDocument()
})

test('saved secret input stays empty and disabling explains existing API key behavior', async () => {
  const { get } = renderPanel()
  expect(await screen.findByLabelText('Shared secret')).toHaveValue('')
  expect(
    screen.getByText(
      'Turning this off stops new account links. Existing Canvas API keys remain active until revoked in API Keys.'
    )
  ).toBeVisible()
  expect(get).toHaveBeenCalledWith(
    '/api/option/canvas-link',
    expect.any(Object)
  )
  expect(get.mock.calls.every(([url]) => url !== '/api/option')).toBe(true)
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
    '/api/option/canvas-link',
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
    '/api/option/canvas-link',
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

const reviewMessage =
  'Review the saved Canvas configuration before making changes.'
const changedMessage =
  'Canvas link configuration changed. Reload the page and try again.'

test.each([
  [true, 'incomplete'],
  [false, 'disabled'],
] as const)(
  'reports legacy compatibility even when enabled=%s',
  async (enabled, status) => {
    const data = {
      ...initial,
      enabled,
      status,
      validation_code: 'CANVAS_LINK_LEGACY_GROUPS' as const,
      validation_error: 'private-marker',
      canvas_groups: ['private-marker'],
    }
    const { client } = renderPanel(data)
    const warning = await screen.findByText(
      'Legacy Canvas groups need a compatible gateway. New authorizations are blocked.'
    )
    expect(warning.closest('[role="alert"]')).toBeVisible()
    expect(screen.queryByText(/private-marker/)).not.toBeInTheDocument()
    expect(
      JSON.stringify(client.getQueryData(['canvas-integration', 7]))
    ).not.toContain('private-marker')
  }
)

test('uses a fixed review notice for unknown configuration warnings', async () => {
  const { get, client } = renderPanel()
  await screen.findByLabelText('Canvas website')
  get.mockResolvedValue({
    data: {
      success: true,
      data: {
        ...initial,
        validation_code: 'private-marker',
        missing_fields: ['private-marker'],
      },
    },
  })
  await act(async () => {
    await client.refetchQueries({ queryKey: ['canvas-integration', 7] })
  })
  expect(await screen.findByText(reviewMessage)).toBeVisible()
  expect(
    screen.queryByText('Ready for new authorizations')
  ).not.toBeInTheDocument()
  expect(
    JSON.stringify(client.getQueryData(['canvas-integration', 7]))
  ).not.toContain('private-marker')
  expect(screen.queryByText(/private-marker/)).not.toBeInTheDocument()
})

test.each([
  [400, 'CANVAS_LINK_INVALID_CONFIG', 'invalid'],
  [409, 'CANVAS_LINK_INVALID_CONFIG', undefined],
  [400, 'CANVAS_LINK_CONFIG_CHANGED', undefined],
  [409, 'private-marker', undefined],
  [500, 'CANVAS_LINK_CONFIG_REVIEW_REQUIRED', undefined],
] as const)(
  'accepts only the expected status/code pair %s / %s',
  (status, code, issue) => {
    expect(
      canvasWriteIssue({
        response: { status, data: { code, message: 'private-marker' } },
      })
    ).toBe(issue)
  }
)

test.each([
  ['save', 'CANVAS_LINK_CONFIG_CHANGED', changedMessage],
  ['save', 'CANVAS_LINK_CONFIG_REVIEW_REQUIRED', reviewMessage],
  ['rotate', 'CANVAS_LINK_CONFIG_CHANGED', changedMessage],
  ['rotate', 'CANVAS_LINK_CONFIG_REVIEW_REQUIRED', reviewMessage],
  ['retire', 'CANVAS_LINK_CONFIG_CHANGED', changedMessage],
  ['retire', 'CANVAS_LINK_CONFIG_REVIEW_REQUIRED', reviewMessage],
] as const)(
  'shows a fixed notice on %s / %s without replay',
  async (action, code, message) => {
    const failure = {
      response: {
        status: 409,
        data: {
          code,
          message: 'private-marker',
          message_key: 'private-marker',
        },
      },
    }
    const put = vi.spyOn(api, 'put').mockRejectedValue(failure)
    const post = vi.spyOn(api, 'post').mockRejectedValue(failure)
    const toastError = vi.spyOn(toast, 'error').mockReturnValue(1)
    const { client, user } = renderPanel({ ...initial, secret_slots: 2 })
    const field = await screen.findByLabelText('Canvas API key name')
    await user.clear(field)
    await user.type(field, 'Draft name')
    if (action === 'save') {
      await user.click(screen.getByRole('button', { name: /Save/ }))
    } else {
      const rotate = action === 'rotate'
      const retireLabel = 'Deactivate previous secret'
      await user.click(
        screen.getByRole('button', {
          name: rotate ? 'Rotate secret' : retireLabel,
        })
      )
      const confirm = await screen.findByRole('alertdialog')
      await user.click(
        within(confirm).getByRole('button', {
          name: rotate ? 'Generate secret' : retireLabel,
        })
      )
    }
    expect(await screen.findByText(message)).toBeVisible()
    expect(toastError.mock.calls).toEqual([[message]])
    expect(field).toHaveValue('Draft name')
    await waitFor(() =>
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    )
    expect(screen.queryByText(/private-marker/)).not.toBeInTheDocument()
    expect(
      JSON.stringify(client.getQueryData(['canvas-integration', 7]))
    ).not.toContain('private-marker')
    expect(put).toHaveBeenCalledTimes(action === 'rotate' ? 0 : 1)
    expect(post).toHaveBeenCalledTimes(action === 'rotate' ? 1 : 0)
  }
)
