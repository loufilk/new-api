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

function renderPanel(
  config = initial,
  role = 100,
  firstRead?: 'empty-error' | 'cached-error' | ReturnType<typeof deferredReply>
) {
  useAuthStore.getState().auth.setUser({ id: 7, username: 'qa-owner', role })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  })
  clients.push(client)
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValue({ data: { success: true, data: config } })
  if (firstRead) {
    if (firstRead === 'cached-error') {
      client.setQueryData(['canvas-integration', 7], initial)
    }
    if (typeof firstRead === 'object') {
      get.mockReturnValueOnce(firstRead.promise)
    } else {
      get.mockRejectedValueOnce({ response: { status: 503 } })
    }
  }
  const mount = () =>
    render(
      <QueryClientProvider client={client}>
        <TooltipProvider>
          <SettingsPageFrame title='Canvas subsite'>
            <CanvasIntegrationPanel />
          </SettingsPageFrame>
        </TooltipProvider>
      </QueryClientProvider>
    )
  const view = mount()
  return { client, get, user: userEvent.setup(), mount, unmount: view.unmount }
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
  'Canvas settings changed. Refresh the saved values without discarding your edits.'
const unknownMessage =
  'The change may already have taken effect. Check the saved status before acting again. A generated secret cannot be retrieved.'
const retainedMessage =
  'Could not load the settings. Your draft is intact. Try again.'
const readyMessage = 'Ready for new authorizations'
const adminKey = ['canvas-integration', 7]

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
    const { client, get, user } = renderPanel({ ...initial, secret_slots: 2 })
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
    await waitFor(() =>
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    )
    expect(toastError).not.toHaveBeenCalled()
    expect(screen.queryByText(readyMessage)).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Save/ })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Rotate secret' })).toBeDisabled()
    expect(
      screen.getByRole('button', { name: 'Deactivate previous secret' })
    ).toBeDisabled()
    expect(field).toHaveValue('Draft name')

    expect(screen.queryByText(/private-marker/)).not.toBeInTheDocument()
    expect(
      JSON.stringify(client.getQueryData(['canvas-integration', 7]))
    ).not.toContain('private-marker')
    const write = action === 'rotate' ? post : put
    expect(write.mock.calls[0]?.[2]).toMatchObject({
      timeout: 30_000,
      singleUseAuthorization: true,
      skipAuthRefresh: true,
    })
    expect(get).toHaveBeenCalledTimes(1)
    get.mockRejectedValueOnce(
      message === reviewMessage
        ? { response: { status: 503 } }
        : { isAxiosError: true, code: 'ERR_NETWORK' }
    )
    const refresh = () => screen.getByRole('button', { name: 'Refresh status' })
    await user.click(refresh())
    expect(await screen.findByText(retainedMessage)).toBeVisible()
    expect(screen.getAllByText(message)).toHaveLength(1)
    expect(screen.getByLabelText('Canvas API key name')).toBe(field)
    expect(field).toHaveValue('Draft name')
    expect(screen.queryByText(readyMessage)).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Save/ })).toBeDisabled()
    get.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          ...initial,
          enabled: false,
          status: 'disabled',
          site_url: 'https://fresh.example.com',
          token_name: 'Server edit',
        },
      },
    })
    await user.click(refresh())
    expect(await screen.findByText('New authorizations disabled')).toBeVisible()
    await waitFor(() =>
      expect(screen.getByLabelText('Canvas website')).toHaveValue(
        'https://fresh.example.com'
      )
    )
    expect(screen.getByLabelText('Canvas API key name')).toBe(field)
    expect(field).toHaveValue('Draft name')
    expect(screen.queryByText(readyMessage)).not.toBeInTheDocument()
    await waitFor(() =>
      expect(screen.queryByText(message)).not.toBeInTheDocument()
    )
    expect(screen.queryByText(retainedMessage)).not.toBeInTheDocument()
    expect(get.mock.calls.map(([url]) => url)).toEqual(
      Array(3).fill('/api/option/canvas-link')
    )
    expect(put).toHaveBeenCalledTimes(action === 'rotate' ? 0 : 1)
    expect(post).toHaveBeenCalledTimes(action === 'rotate' ? 1 : 0)
  }
)

test.each(['empty-error', 'cached-error'] as const)(
  'an initial %s never renders a cached form until a successful read',
  async (mode) => {
    const { get, user } = renderPanel(initial, 100, mode)
    const retry = await screen.findByRole('button', { name: 'Retry' })
    expect(screen.queryByLabelText('Canvas website')).not.toBeInTheDocument()
    expect(screen.queryByText(readyMessage)).not.toBeInTheDocument()
    await user.click(retry)
    expect(await screen.findByLabelText('Canvas website')).toHaveValue(
      initial.site_url
    )
    expect(get).toHaveBeenCalledTimes(2)
  }
)

test.each([
  'CANVAS_LINK_CONFIG_REVIEW_REQUIRED',
  'CANVAS_LINK_LEGACY_GROUPS',
] as const)(
  'one review warning after review conflict with prior %s',
  async (validation_code) => {
    const put = vi.spyOn(api, 'put').mockRejectedValueOnce({
      response: {
        status: 409,
        data: { code: 'CANVAS_LINK_CONFIG_REVIEW_REQUIRED' },
      },
    })
    const { user } = renderPanel({
      ...initial,
      enabled: false,
      status: 'disabled',
      validation_code,
    })
    const field = await screen.findByLabelText('Canvas API key name')
    await user.type(field, ' draft')
    await user.click(screen.getByRole('button', { name: /Save/ }))
    expect(
      await screen.findByRole('button', { name: 'Refresh status' })
    ).toBeVisible()
    expect(screen.getAllByText('New authorizations disabled')).toHaveLength(1)
    expect(
      screen.getAllByText(
        validation_code === 'CANVAS_LINK_LEGACY_GROUPS'
          ? 'Legacy Canvas groups need a compatible gateway. New authorizations are blocked.'
          : reviewMessage
      )
    ).toHaveLength(1)
    expect(screen.getAllByRole('alert')).toHaveLength(1)
    expect(put).toHaveBeenCalledTimes(1)
  }
)

async function requestRotation(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole('button', { name: 'Rotate secret' }))
  const dialog = await screen.findByRole('alertdialog')
  await user.click(
    within(dialog).getByRole('button', { name: 'Generate secret' })
  )
}

test('an unanswered rotation only permits a redacted read before further changes', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockRejectedValueOnce({ isAxiosError: true, code: 'ETIMEDOUT' })
  const put = vi.spyOn(api, 'put')
  const { get, user } = renderPanel()
  await requestRotation(user)
  expect(await screen.findByText(unknownMessage)).toBeVisible()
  await waitFor(() =>
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  )
  expect(screen.queryByText(readyMessage)).not.toBeInTheDocument()
  expect(
    screen.queryByText('Copy your new shared secret')
  ).not.toBeInTheDocument()
  expect(get).toHaveBeenCalledTimes(1)
  expect(screen.getByRole('button', { name: 'Rotate secret' })).toBeDisabled()
  get.mockResolvedValueOnce({
    data: { success: true, data: { ...initial, secret_slots: 2 } },
  })
  await user.click(screen.getByRole('button', { name: 'Refresh status' }))
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Deactivate previous secret' })
    ).toBeEnabled()
  )
  expect(screen.getByText(unknownMessage)).toBeVisible()
  expect(get).toHaveBeenCalledTimes(2)
  expect(post).toHaveBeenCalledTimes(1)
  expect(post.mock.calls[0]?.[2]).toMatchObject({ timeout: 30_000 })
  expect(put).not.toHaveBeenCalled()
})

test.each([
  'read denial',
  'role loss',
  'owner change',
  'new session',
  'dismiss',
] as const)(
  'a temporary read outage preserves the live copy dialog until %s',
  async (end) => {
    const secret = 'fixture-only-shared-value'
    const post = vi.spyOn(api, 'post').mockResolvedValueOnce({
      data: {
        success: true,
        data: { secret, config: { ...initial, secret_slots: 2 } },
      },
    })
    const { client, get, user } = renderPanel()
    await requestRotation(user)
    const value = await screen.findByText(secret)
    get.mockRejectedValueOnce({ response: { status: 503 } })
    await act(async () => {
      await client.refetchQueries({ queryKey: adminKey, exact: true })
    })
    await screen.findByText(retainedMessage)
    expect(screen.getByText(secret)).toBe(value)
    expect(value).toBeVisible()
    expect(JSON.stringify(client.getQueryData(adminKey))).not.toContain(secret)
    expect(client.getMutationCache().getAll()).toHaveLength(0)
    if (end === 'read denial') {
      get.mockRejectedValueOnce({ response: { status: 403 } })
      await act(async () => {
        await client.refetchQueries({ queryKey: adminKey, exact: true })
      })
      expect(await screen.findByText('Permission denied')).toBeVisible()
      expect(client.getQueryData(adminKey)).toBeNull()
    } else if (end === 'role loss') {
      act(() => {
        useAuthStore
          .getState()
          .auth.setUser({ id: 7, username: 'qa-owner', role: 10 })
      })
      expect(await screen.findByText('Permission denied')).toBeVisible()
    } else if (end === 'owner change' || end === 'new session') {
      get.mockRejectedValueOnce({ response: { status: 503 } })
      act(() => {
        const { auth } = useAuthStore.getState()
        if (end === 'new session') auth.reset()
        auth.setUser({
          id: end === 'new session' ? 7 : 8,
          username: 'qa-other',
          role: 100,
        })
      })
      expect(await screen.findByRole('button', { name: 'Retry' })).toBeVisible()
    } else {
      await user.click(screen.getByRole('button', { name: 'Done' }))
      await user.click(
        await screen.findByRole('button', { name: 'Refresh status' })
      )
      expect(await screen.findByText(readyMessage)).toBeVisible()
    }
    await waitFor(() =>
      expect(screen.queryByText(secret)).not.toBeInTheDocument()
    )
    if (end !== 'dismiss') {
      expect(screen.queryByLabelText('Canvas website')).not.toBeInTheDocument()
    }
    expect(post).toHaveBeenCalledTimes(1)
  }
)

test.each([401, 403])(
  'write denial %i revokes the mounted form without another write',
  async (status) => {
    const put = vi
      .spyOn(api, 'put')
      .mockRejectedValueOnce({ response: { status } })
    const { user, client } = renderPanel()
    await user.type(
      await screen.findByLabelText('Canvas API key name'),
      ' draft'
    )
    await user.click(screen.getByRole('button', { name: /Save/ }))
    expect(await screen.findByText('Permission denied')).toBeVisible()
    expect(
      screen.queryByLabelText('Canvas API key name')
    ).not.toBeInTheDocument()
    expect(client.getQueryData(adminKey)).toBeNull()
    expect(put).toHaveBeenCalledTimes(1)
  }
)

test('a cancelled read cannot acknowledge a conflicting save', async () => {
  const put = vi.spyOn(api, 'put').mockRejectedValueOnce({
    response: { status: 409, data: { code: 'CANVAS_LINK_CONFIG_CHANGED' } },
  })
  const { client, user, get } = renderPanel()
  await user.type(
    await screen.findByLabelText('Canvas API key name'),
    ' unsaved'
  )
  await user.click(screen.getByRole('button', { name: /Save/ }))
  get.mockImplementationOnce(
    (_url, config) =>
      new Promise((_resolve, reject) => {
        config?.signal?.addEventListener?.('abort', () =>
          reject(new Error('read cancelled'))
        )
      })
  )
  await user.click(
    await screen.findByRole('button', { name: 'Refresh status' })
  )
  await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
  await act(async () => {
    await client.cancelQueries({ queryKey: adminKey, exact: true })
  })
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Refresh status' })).toBeEnabled()
  )
  expect(screen.getByText(changedMessage)).toBeVisible()
  expect(screen.queryByText(readyMessage)).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: /Save/ })).toBeDisabled()
  expect(put).toHaveBeenCalledTimes(1)
})

function deferredReply() {
  let resolve: (reply: { data: { success: boolean; data: unknown } }) => void
  let reject: (reason: unknown) => void
  const promise = new Promise<{ data: { success: boolean; data: unknown } }>(
    (ok, fail) => {
      resolve = ok
      reject = fail
    }
  )
  return {
    promise,
    respond: (data: unknown) => resolve({ data: { success: true, data } }),
    fail: (status: number) => reject({ response: { status } }),
  }
}

async function requestEdit(
  user: ReturnType<typeof userEvent.setup>,
  action: 'save' | 'rotate' | 'retire'
) {
  if (action === 'rotate') return requestRotation(user)
  if (action === 'save') {
    await user.type(
      await screen.findByLabelText('Canvas API key name'),
      ' draft'
    )
    await user.click(screen.getByRole('button', { name: /Save/ }))
    return
  }
  const label = 'Deactivate previous secret'
  await user.click(await screen.findByRole('button', { name: label }))
  await user.click(
    within(await screen.findByRole('alertdialog')).getByRole('button', {
      name: label,
    })
  )
}

// Let a response arrive even after abort; a cancelled transport isn't a
// substitute for guarding callbacks belonging to the old panel.
test.each([
  ['save', 200],
  ['save', 403],
  ['save', 400],
  ['save', 409],
  ['rotate', 200],
  ['rotate', 403],
  ['retire', 200],
  ['retire', 400],
] as const)(
  'a late %s %i cannot replace this session’s remounted panel',
  async (action, status) => {
    const reply = deferredReply()
    const put = vi.spyOn(api, 'put')
    const post = vi.spyOn(api, 'post')
    if (action === 'rotate') post.mockReturnValueOnce(reply.promise)
    else put.mockReturnValueOnce(reply.promise)
    const success = vi.spyOn(toast, 'success').mockReturnValue(1)
    const error = vi.spyOn(toast, 'error').mockReturnValue(1)
    const warning = vi.spyOn(toast, 'warning').mockReturnValue(1)
    const { get, user, client, unmount, mount } = renderPanel({
      ...initial,
      secret_slots: 2,
    })
    await requestEdit(user, action)
    const write = action === 'rotate' ? post : put
    await waitFor(() => expect(write).toHaveBeenCalledTimes(1))
    const signal = write.mock.calls[0]?.[2]?.signal
    expect(signal?.aborted).toBe(false)
    unmount()
    expect(signal?.aborted).toBe(true)
    const fresh = { ...initial, token_name: 'Fresh panel' }
    get.mockResolvedValueOnce({ data: { success: true, data: fresh } })
    mount()
    const field = await screen.findByLabelText('Canvas API key name')
    expect(field).toHaveValue('Fresh panel')
    const saved = client.getQueryData(adminKey)
    const next = deferredReply()
    get.mockReturnValueOnce(next.promise)
    let reading = Promise.resolve()
    act(() => {
      reading = client.refetchQueries({ queryKey: adminKey, exact: true })
    })
    await waitFor(() => expect(get).toHaveBeenCalledTimes(3))
    const readSignal = get.mock.calls[2]?.[1]?.signal
    const cancel = vi.spyOn(client, 'cancelQueries')
    const putCache = vi.spyOn(client, 'setQueryData')
    const invalidate = vi.spyOn(client, 'invalidateQueries')
    await act(async () => {
      if (status !== 200) reply.fail(status)
      else if (action === 'rotate') {
        reply.respond({ secret: 'mock-only-value', config: initial })
      } else reply.respond(initial)
      await reply.promise.catch(() => undefined)
    })
    expect(readSignal?.aborted).toBe(false)
    expect(cancel).not.toHaveBeenCalled()
    expect(putCache).not.toHaveBeenCalled()
    expect(invalidate).not.toHaveBeenCalled()
    expect(client.getQueryData(adminKey)).toBe(saved)
    expect(field).toHaveValue('Fresh panel')
    expect(success).not.toHaveBeenCalled()
    expect(error).not.toHaveBeenCalled()
    expect(warning).not.toHaveBeenCalled()
    expect(
      screen.queryByText('Copy your new shared secret')
    ).not.toBeInTheDocument()
    expect(screen.queryByText(unknownMessage)).not.toBeInTheDocument()
    expect(screen.queryByText(changedMessage)).not.toBeInTheDocument()
    await act(async () => {
      next.respond({ ...initial, token_name: 'Latest panel' })
      await reading
    })
    await waitFor(() => expect(field).toHaveValue('Latest panel'))
    expect(post.mock.calls.length + put.mock.calls.length).toBe(1)
  }
)

test('unmounting during save validation cannot dispatch a late write', async () => {
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true, data: initial } })
  const { user, mount, unmount } = renderPanel()
  const field = await screen.findByLabelText('Canvas API key name')
  await user.type(field, ' edited')
  const form = field.closest('form')
  if (!form) throw new Error('expected form')
  fireEvent.submit(form)
  unmount()
  mount()
  expect(await screen.findByLabelText('Canvas API key name')).toHaveValue(
    initial.token_name
  )
  expect(put).not.toHaveBeenCalled()
})

test.each(['role loss', 'new owner', 'same user signs in again'] as const)(
  'pending rotation after %s cannot publish the old one-time response',
  async (change) => {
    const old = deferredReply()
    const post = vi.spyOn(api, 'post').mockReturnValueOnce(old.promise)
    const { client, user, get } = renderPanel()
    await requestRotation(user)
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    const denied = change === 'role loss'
    if (!denied) {
      get.mockResolvedValueOnce({
        data: {
          success: true,
          data: { ...initial, token_name: 'New session' },
        },
      })
    }
    act(() => {
      const { auth } = useAuthStore.getState()
      if (change === 'same user signs in again') auth.reset()
      auth.setUser({
        id: change === 'new owner' ? 9 : 7,
        username: 'qa-return',
        role: denied ? 10 : 100,
      })
    })
    if (denied) {
      expect(await screen.findByText('Permission denied')).toBeVisible()
    } else {
      expect(await screen.findByLabelText('Canvas API key name')).toHaveValue(
        'New session'
      )
    }
    expect(post.mock.calls[0]?.[2]?.signal?.aborted).toBe(true)
    const changeCache = vi.spyOn(client, 'setQueryData')
    await act(async () => {
      old.respond({
        secret: 'fixture-response-only',
        config: { ...initial, secret_slots: 2 },
      })
      await old.promise
    })
    expect(changeCache).not.toHaveBeenCalled()
    expect(
      screen.queryByText('Copy your new shared secret')
    ).not.toBeInTheDocument()
    expect(screen.queryByText('fixture-response-only')).not.toBeInTheDocument()
    expect(client.getMutationCache().getAll()).toHaveLength(0)
    expect(post).toHaveBeenCalledTimes(1)
    if (denied) {
      expect(screen.queryByLabelText('Canvas website')).not.toBeInTheDocument()
    } else {
      expect(screen.getByLabelText('Canvas API key name')).toHaveValue(
        'New session'
      )
    }
  }
)

test.each(['manual cache success', 'superseding read'] as const)(
  'a cancelled conflict read is not acknowledged by %s',
  async (mode) => {
    const put = vi.spyOn(api, 'put').mockRejectedValueOnce({
      response: { status: 409, data: { code: 'CANVAS_LINK_CONFIG_CHANGED' } },
    })
    const { client, user, get } = renderPanel()
    await requestEdit(user, 'save')
    const button = () => screen.getByRole('button', { name: 'Refresh status' })
    await screen.findByText(changedMessage)
    const delayed = deferredReply()
    get.mockReturnValueOnce(delayed.promise)
    await user.click(button())
    await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
    const signal = get.mock.calls[1]?.[1]?.signal
    await act(async () => {
      if (mode === 'manual cache success') {
        const cancelled = client.cancelQueries({
          queryKey: adminKey,
          exact: true,
        })
        client.setQueryData(adminKey, { ...initial })
        await cancelled
      } else {
        await client.refetchQueries({ queryKey: adminKey, exact: true })
      }
      delayed.respond({ ...initial, token_name: 'Obsolete response' })
      await delayed.promise
    })
    expect(signal?.aborted).toBe(true)
    await waitFor(() => expect(button()).toBeEnabled())
    expect(screen.getByText(changedMessage)).toBeVisible()
    expect(screen.queryByText(readyMessage)).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Save/ })).toBeDisabled()
    expect(screen.getByLabelText('Canvas API key name')).toHaveValue(
      `${initial.token_name} draft`
    )
    const before = get.mock.calls.length
    await user.click(button())
    expect(await screen.findByText(readyMessage)).toBeVisible()
    expect(get).toHaveBeenCalledTimes(before + 1)
    expect(screen.queryByText(changedMessage)).not.toBeInTheDocument()
    expect(put).toHaveBeenCalledTimes(1)
  }
)

test.each(['save', 'retire'] as const)(
  'a transport timeout on %s only offers a status read',
  async (action) => {
    const put = vi
      .spyOn(api, 'put')
      .mockRejectedValueOnce({ isAxiosError: true, code: 'ECONNABORTED' })
    const { get, user } = renderPanel({ ...initial, secret_slots: 2 })
    await requestEdit(user, action)
    expect(await screen.findByText(unknownMessage)).toBeVisible()
    await waitFor(() =>
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    )
    expect(put.mock.calls[0]?.[2]).toMatchObject({
      timeout: 30000,
      skipAuthRefresh: true,
      singleUseAuthorization: true,
    })
    expect(screen.getByRole('button', { name: 'Rotate secret' })).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Refresh status' }))
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Rotate secret' })
      ).toBeEnabled()
    )
    expect(screen.getByText(unknownMessage)).toBeVisible()
    expect(get).toHaveBeenCalledTimes(2)
    expect(put).toHaveBeenCalledTimes(1)
  }
)

test('read denial revokes the previous proof even if a cache entry reappears', async () => {
  const { client, get, user } = renderPanel()
  await screen.findByLabelText('Canvas website')
  get.mockRejectedValueOnce({ response: { status: 403 } })
  await act(async () => {
    await client.refetchQueries({ queryKey: adminKey, exact: true })
  })
  expect(await screen.findByText('Permission denied')).toBeVisible()
  act(() => {
    client.setQueryData(adminKey, { ...initial, token_name: 'Cached' })
  })
  const retry = await screen.findByRole('button', { name: 'Retry' })
  expect(screen.queryByLabelText('Canvas website')).not.toBeInTheDocument()
  await user.click(retry)
  expect(await screen.findByLabelText('Canvas API key name')).toHaveValue(
    initial.token_name
  )
  expect(get).toHaveBeenCalledTimes(3)
})

test.each(['Rotate secret', 'Deactivate previous secret'])(
  'a transient read closes %s and recovery cannot reopen it',
  async (name) => {
    const { client, get, user } = renderPanel({ ...initial, secret_slots: 2 })
    const post = vi.spyOn(api, 'post')
    const put = vi.spyOn(api, 'put')
    await user.click(await screen.findByRole('button', { name }))
    await screen.findByRole('alertdialog')
    get.mockRejectedValueOnce({ response: { status: 503 } })
    await act(async () => {
      await client.refetchQueries({ queryKey: adminKey, exact: true })
    })
    const refresh = await screen.findByRole('button', {
      name: 'Refresh status',
    })
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name })).toBeDisabled()
    await user.click(refresh)
    await waitFor(() =>
      expect(screen.getByRole('button', { name })).toBeEnabled()
    )
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(get).toHaveBeenCalledTimes(3)
    expect(post).not.toHaveBeenCalled()
    expect(put).not.toHaveBeenCalled()
  }
)

test('a cache write cannot authorize the panel when the first read was cancelled', async () => {
  const late = deferredReply()
  const { get, client, user } = renderPanel(initial, 100, late)
  await waitFor(() => expect(get).toHaveBeenCalledTimes(1))
  await act(async () => {
    const cancelled = client.cancelQueries({ queryKey: adminKey, exact: true })
    client.setQueryData(adminKey, { ...initial, token_name: 'Not verified' })
    await cancelled
    late.respond({ ...initial, token_name: 'Obsolete response' })
    await late.promise
  })
  const retry = await screen.findByRole('button', { name: 'Retry' })
  expect(screen.queryByLabelText('Canvas API key name')).not.toBeInTheDocument()
  expect(get.mock.calls[0]?.[1]?.signal?.aborted).toBe(true)
  await user.click(retry)
  expect(await screen.findByLabelText('Canvas API key name')).toHaveValue(
    initial.token_name
  )
  expect(get).toHaveBeenCalledTimes(2)
})

test('leaving during cancellation prevents the subsequent cache write and toast', async () => {
  const saved = deferredReply()
  const put = vi.spyOn(api, 'put').mockReturnValueOnce(saved.promise)
  const success = vi.spyOn(toast, 'success').mockReturnValue(1)
  const { user, client, unmount, mount } = renderPanel()
  await requestEdit(user, 'save')
  await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
  const putCache = vi.spyOn(client, 'setQueryData')
  const cancel = vi
    .spyOn(client, 'cancelQueries')
    .mockImplementationOnce(() => {
      unmount()
      return Promise.resolve()
    })
  await act(async () => {
    saved.respond({ ...initial, token_name: 'Old reply' })
    await saved.promise
  })
  expect(cancel).toHaveBeenCalledTimes(1)
  expect(putCache).not.toHaveBeenCalled()
  expect(success).not.toHaveBeenCalled()
  mount()
  expect(await screen.findByLabelText('Canvas API key name')).toHaveValue(
    initial.token_name
  )
  expect(put).toHaveBeenCalledTimes(1)
})

test.each([401, 403])(
  'read denial %i while rotation is pending cannot be undone by its response',
  async (status) => {
    const late = deferredReply()
    const post = vi.spyOn(api, 'post').mockReturnValueOnce(late.promise)
    const { user, client, get } = renderPanel()
    await requestRotation(user)
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    get.mockRejectedValueOnce({ response: { status } })
    await act(async () => {
      await client.refetchQueries({ queryKey: adminKey, exact: true })
    })
    expect(await screen.findByText('Permission denied')).toBeVisible()
    expect(post.mock.calls[0]?.[2]?.signal?.aborted).toBe(true)
    await act(async () => {
      late.respond({ secret: 'fixture-response-only', config: initial })
      await late.promise
    })
    expect(client.getQueryData(adminKey)).toBeNull()
    expect(
      screen.queryByText('Copy your new shared secret')
    ).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Canvas website')).not.toBeInTheDocument()
    expect(get).toHaveBeenCalledTimes(2)
    expect(post).toHaveBeenCalledTimes(1)
  }
)

const reviewFragment = '#canvas-legacy-name-review'
const conflict = {
  validation_code: 'CANVAS_LINK_V1_NAME_CONFLICT',
  saved_enabled: true,
}
const conflictMessage =
  'The saved Canvas API key name matches the default text key name. This configuration cannot authorize new connections. This view is read-only.'
const inconclusive = 'The check was inconclusive. It does not change settings.'

function withFragment<T>(mount: () => T) {
  const url = window.location.href
  const state = window.history.state
  try {
    window.history.replaceState(state, '', reviewFragment)
    return mount()
  } finally {
    // Returning to a plain URL must not turn a mounted check into a form.
    window.history.replaceState(state, '', url)
  }
}

function noEditor() {
  expect(screen.queryByLabelText('Canvas website')).not.toBeInTheDocument()
  expect(screen.queryByLabelText('Shared secret')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', {
      name: /Save|Rotate secret|Generate secret|Deactivate previous secret/,
    })
  ).not.toBeInTheDocument()
}

test('ordinary review never opts in or replaces a draft after a fragment change', async () => {
  const { user, get } = renderPanel({
    ...initial,
    validation_code: 'CANVAS_LINK_CONFIG_REVIEW_REQUIRED',
  })
  const link = await screen.findByRole('link', {
    name: /Canvas key name check/,
  })
  expect(link).toHaveAttribute(
    'href',
    '/system-settings/auth/canvas' + reviewFragment
  )
  expect(link).toHaveAttribute('target', '_blank')
  expect(link).toHaveAttribute('rel', 'noopener noreferrer')
  const name = screen.getByLabelText('Canvas API key name')
  withFragment(() =>
    fireEvent.change(name, { target: { value: 'ordinary draft' } })
  )
  expect(screen.getByLabelText('Canvas API key name')).toBe(name)
  expect(name).toHaveValue('ordinary draft')
  expect(link).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Rotate secret' }))
  expect(await screen.findByRole('alertdialog')).toBeVisible()
  expect(get).toHaveBeenCalledTimes(1)
  expect(get.mock.calls[0]?.[1]?.params).toBeUndefined()
})

test('a live one-time copy dialog and its editor stay put across fragment-only rerenders', async () => {
  const config: CanvasIntegrationConfig = {
    ...initial,
    validation_code: 'CANVAS_LINK_CONFIG_REVIEW_REQUIRED',
  }
  const secret = 'fixture-only-once'
  vi.spyOn(api, 'post').mockResolvedValueOnce({
    data: { success: true, data: { secret, config } },
  })
  const { user, get } = renderPanel(config)
  const name = await screen.findByLabelText('Canvas API key name')
  await user.click(screen.getByRole('button', { name: 'Rotate secret' }))
  const confirm = await screen.findByRole('alertdialog')
  await user.click(
    within(confirm).getByRole('button', { name: 'Generate secret' })
  )
  const copy = await screen.findByText(secret)
  withFragment(() =>
    act(() =>
      useAuthStore
        .getState()
        .auth.setUser({ id: 7, username: 'qa-owner', role: 100 })
    )
  )
  expect(screen.getByText(secret)).toBe(copy)
  expect(screen.queryByText(/Canvas key name check/)).not.toBeInTheDocument()
  expect(get).toHaveBeenCalledTimes(1)
  await user.click(screen.getByRole('button', { name: 'Done' }))
  expect(screen.getByLabelText('Canvas API key name')).toBe(name)
})

test.each([true, false])(
  'isolated check reports saved_enabled=%s without loading or populating the editor',
  async (enabled) => {
    const put = vi.spyOn(api, 'put')
    const post = vi.spyOn(api, 'post')
    const reply = deferredReply()
    const { user, get, client } = withFragment(() => renderPanel())
    get.mockReturnValueOnce(reply.promise.then((r) => ({ ...r, status: 200 })))
    expect(get).not.toHaveBeenCalled()
    noEditor()
    await user.click(screen.getByRole('button', { name: 'Check' }))
    expect(get).toHaveBeenCalledWith(
      '/api/option/canvas-link',
      expect.objectContaining({
        params: { review_legacy_name: '1' },
        skipAuthRefresh: true,
        skipErrorHandler: true,
        timeout: 15000,
      })
    )
    expect(screen.getByText('Checking…')).toBeVisible()
    noEditor()
    await act(async () => {
      reply.respond({ ...conflict, saved_enabled: enabled })
      await reply.promise
    })
    expect(await screen.findByText(conflictMessage)).toBeVisible()
    expect(
      screen.getByText(
        'Saved switch state: ' + (enabled ? 'Enabled' : 'Disabled')
      )
    ).toBeVisible()
    noEditor()
    expect(
      screen.queryByRole('button', { name: 'Check' })
    ).not.toBeInTheDocument()
    expect(get).toHaveBeenCalledTimes(1)
    expect(client.getQueryCache().getAll()).toHaveLength(0)
    expect(client.getMutationCache().getAll()).toHaveLength(0)
    expect(put).not.toHaveBeenCalled()
    expect(post).not.toHaveBeenCalled()
    noEditor()
  }
)

test.each([
  { data: null },
  { data: initial },
  { data: { ...conflict, saved_enabled: 'true' } },
  { data: { ...conflict, secret: 'fixture-only' } },
  { data: { validation_code: 'CANVAS_LINK_V1_NAME_UNCONFIRMED' } },
])('a non-diagnostic reply stays read-only, case %#', async ({ data }) => {
  const { user, get, client } = withFragment(() => renderPanel())
  client.setQueryDefaults(adminKey, { gcTime: Infinity })
  client.setQueryData(adminKey, initial)
  get.mockResolvedValueOnce({ status: 200, data: { success: true, data } })
  await user.click(screen.getByRole('button', { name: 'Check' }))
  expect(await screen.findByText(inconclusive)).toBeVisible()
  expect(
    screen.queryByText(/fixture-only|canvas\.example/)
  ).not.toBeInTheDocument()
  expect(client.getQueryData(adminKey)).toBe(initial)
  noEditor()
})

test.each([
  { status: 206, data: { success: true, data: conflict } },
  { status: 200, data: null },
  { status: 200, data: { success: false, data: conflict } },
  {
    status: 200,
    data: { success: true, data: conflict, secret: 'fixture-only' },
  },
])('invalid check envelope stays isolated, case %#', async (response) => {
  const { user, get } = withFragment(() => renderPanel())
  get.mockResolvedValueOnce(response)
  await user.click(screen.getByRole('button', { name: 'Check' }))
  expect(await screen.findByText(inconclusive)).toBeVisible()
  expect(screen.queryByText(/fixture-only/)).not.toBeInTheDocument()
  noEditor()
})

test.each([401, 403, 409, 503])(
  'isolated check HTTP %i cannot load an editor',
  async (status) => {
    const { user, get } = withFragment(() => renderPanel())
    get.mockRejectedValueOnce({ response: { status } })
    await user.click(screen.getByRole('button', { name: 'Check' }))
    expect(
      await screen.findByText(
        status === 401 || status === 403 ? 'Permission denied' : inconclusive
      )
    ).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Check' })
    ).not.toBeInTheDocument()
    expect(get).toHaveBeenCalledTimes(1)
    noEditor()
  }
)

test.each([1, 10])('role %i cannot start a standalone check', (role) => {
  const { get } = withFragment(() => renderPanel(initial, role))
  expect(screen.getByText('Permission denied')).toBeInTheDocument()
  expect(get).not.toHaveBeenCalled()
  noEditor()
})

test.each(['unmount', 'role loss', 'same-tick role reset', 'new owner'])(
  'late isolated status after %s is discarded',
  async (change) => {
    const reply = deferredReply()
    const { user, get, unmount } = withFragment(() => renderPanel())
    get.mockReturnValueOnce(reply.promise.then((r) => ({ ...r, status: 200 })))
    await user.click(screen.getByRole('button', { name: 'Check' }))
    const signal = get.mock.calls[0]?.[1]?.signal
    expect(signal?.aborted).toBe(false)
    if (change === 'unmount') {
      unmount()
    } else {
      act(() => {
        const { setUser } = useAuthStore.getState().auth
        setUser(
          change === 'new owner'
            ? { id: 8, username: 'next-owner', role: 100 }
            : { id: 7, username: 'qa-owner', role: 10 }
        )
        if (change === 'same-tick role reset') {
          setUser({ id: 7, username: 'qa-owner', role: 100 })
        }
      })
    }
    expect(signal?.aborted).toBe(true)
    await act(async () => {
      reply.respond(conflict)
      await reply.promise
    })
    expect(screen.queryByText(conflictMessage)).not.toBeInTheDocument()
    if (change === 'role loss' || change === 'same-tick role reset') {
      expect(screen.getByText('Permission denied')).toBeInTheDocument()
    }
    expect(get).toHaveBeenCalledTimes(1)
    noEditor()
  }
)
