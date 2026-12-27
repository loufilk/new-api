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
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import axios from 'axios'
import { createInstance, type i18n } from 'i18next'
import { useState, type ComponentProps } from 'react'
import { I18nextProvider } from 'react-i18next'
import { toast } from 'sonner'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import zhTW from '@/i18n/locales/zh-TW.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'

import {
  saveBar,
  SettingsPageFixture,
} from '../../__tests__/settings-page-fixture'
import { OAuthSection } from '../oauth-section'

const defaults: ComponentProps<typeof OAuthSection>['defaultValues'] = {
  GitHubOAuthEnabled: false,
  GitHubClientId: '',
  GitHubClientSecret: '',
  'discord.enabled': false,
  'discord.client_id': '',
  'discord.client_secret': '',
  'oidc.enabled': false,
  'oidc.display_name': '',
  'oidc.client_id': '',
  'oidc.client_secret': '',
  'oidc.well_known': '',
  'oidc.authorization_endpoint': '',
  'oidc.token_endpoint': '',
  'oidc.user_info_endpoint': '',
  GoogleOAuthEnabled: false,
  'google.client_id': '',
  'google.client_secret': '',
  'google.client_secret_configured': false,
  TelegramOAuthEnabled: false,
  'telegram.client_id': '',
  'telegram.client_secret': '',
  LinuxDOOAuthEnabled: false,
  LinuxDOClientId: '',
  LinuxDOClientSecret: '',
  LinuxDOMinimumTrustLevel: '',
  WeChatAuthEnabled: false,
  WeChatServerAddress: '',
  WeChatServerToken: '',
  WeChatAccountQRCodeImageURL: '',
}

let testI18n: i18n

function Fixture(props: { values?: Partial<typeof defaults> }) {
  const [client] = useState(
    () => new QueryClient({ defaultOptions: { mutations: { retry: false } } })
  )

  return (
    <I18nextProvider i18n={testI18n}>
      <QueryClientProvider client={client}>
        <SettingsPageFixture>
          <OAuthSection
            defaultValues={{ ...defaults, ...props.values }}
            serverAddress='https://gateway.example.com'
          />
        </SettingsPageFixture>
      </QueryClientProvider>
    </I18nextProvider>
  )
}

async function renderSettings(values?: Partial<typeof defaults>) {
  const route = createRootRoute({
    component: () => <Fixture values={values} />,
  })
  const router = createRouter({
    routeTree: route,
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  render(<RouterProvider router={router} />)
}

beforeEach(async () => {
  testI18n = createInstance()
  await testI18n.init({
    lng: 'en',
    fallbackLng: 'en',
    resources: { en: { translation: {} }, zh, 'zh-TW': zhTW },
    interpolation: { escapeValue: false },
  })
  vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
})

describe('OAuth settings saves', () => {
  it('keeps Google disabled until its client configuration is complete', async () => {
    const user = userEvent.setup()
    await renderSettings()
    await user.click(screen.getByRole('tab', { name: 'Google' }))
    expect(
      screen.getByRole('switch', { name: 'Enable Google OAuth' })
    ).not.toBeChecked()
    expect(
      screen.queryByRole('textbox', { name: 'Client ID' })
    ).not.toBeInTheDocument()
    await user.click(
      screen.getByRole('switch', { name: 'Enable Google OAuth' })
    )
    expect(
      screen.getByText('https://gateway.example.com/oauth/google')
    ).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(screen.getByRole('textbox', { name: 'Client ID' })).toHaveAttribute(
      'aria-invalid',
      'true'
    )
    expect(api.put).not.toHaveBeenCalled()
  })

  it('saves Google credentials before enabling and clears the write-only secret field', async () => {
    const user = userEvent.setup()
    await renderSettings()
    await user.click(screen.getByRole('tab', { name: 'Google' }))
    await user.click(
      screen.getByRole('switch', { name: 'Enable Google OAuth' })
    )
    await user.type(
      screen.getByRole('textbox', { name: 'Client ID' }),
      'test-client.apps.googleusercontent.com'
    )
    await user.type(
      screen.getByLabelText('Client Secret', { selector: 'input' }),
      'synthetic-secret'
    )
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(saveBar()).not.toBeInTheDocument())
    expect(vi.mocked(api.put).mock.calls.map(([, body]) => body)).toEqual([
      {
        key: 'google.client_id',
        value: 'test-client.apps.googleusercontent.com',
      },
      { key: 'google.client_secret', value: 'synthetic-secret' },
      { key: 'GoogleOAuthEnabled', value: true },
    ])
    expect(
      screen.getByLabelText('Client Secret', { selector: 'input' })
    ).toHaveValue('')
    expect(
      screen.getByText(
        'Client secret is configured. Leave blank to keep it unchanged.'
      )
    ).toBeVisible()
  })

  it('does not send a blank secret or the read-only configuration flag when enabling Google', async () => {
    const user = userEvent.setup()
    await renderSettings({
      'google.client_id': 'existing-client',
      'google.client_secret_configured': true,
    })
    await user.click(screen.getByRole('tab', { name: 'Google' }))
    await user.click(
      screen.getByRole('switch', { name: 'Enable Google OAuth' })
    )
    expect(
      screen.getByLabelText('Client Secret', { selector: 'input' })
    ).toHaveValue('')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(api.put).toHaveBeenCalledTimes(1))
    expect(api.put).toHaveBeenCalledWith('/api/option/', {
      key: 'GoogleOAuthEnabled',
      value: true,
    })
  })

  it.each([
    [false, 'provider.example.com/discovery'],
    [true, 'provider.example.com/discovery'],
    [true, 'https://provider.example.com/discovery'],
  ])(
    'saves GitHub independently of unchanged OIDC settings (enabled: %s, URL: %s)',
    async (enabled, url) => {
      const discoveryClient = axios.create()
      vi.spyOn(discoveryClient, 'get').mockRejectedValue(
        new Error('OIDC unavailable')
      )
      const discovery = vi
        .spyOn(axios, 'create')
        .mockReturnValue(discoveryClient)
      const errorToast = vi.spyOn(toast, 'error')
      const user = userEvent.setup()
      await renderSettings({
        GitHubOAuthEnabled: true,
        'oidc.enabled': enabled,
        'oidc.well_known': url,
      })
      await user.type(
        screen.getByRole('textbox', { name: 'Client ID' }),
        'github-client'
      )
      await user.click(screen.getByRole('button', { name: 'Save' }))

      await waitFor(() =>
        expect(api.put).toHaveBeenCalledWith('/api/option/', {
          key: 'GitHubClientId',
          value: 'github-client',
        })
      )
      expect(api.put).toHaveBeenCalledTimes(1)
      expect(discovery).not.toHaveBeenCalled()
      expect(errorToast).not.toHaveBeenCalled()
      expect(screen.getByRole('tab', { name: 'GitHub' })).toHaveAttribute(
        'aria-selected',
        'true'
      )
      await waitFor(() => expect(saveBar()).not.toBeInTheDocument())
    }
  )

  it.each([
    ['GitHub', 'GitHubClientId', 'GitHubOAuthEnabled'],
    ['Discord', 'discord.client_id', 'discord.enabled'],
    ['LinuxDO', 'LinuxDOClientId', 'LinuxDOOAuthEnabled'],
  ])(
    'stores the %s client before turning sign-in on, because the server checks it',
    async (provider, idKey, switchKey) => {
      const user = userEvent.setup()
      await renderSettings()
      await user.click(screen.getByRole('tab', { name: provider }))
      await user.click(
        screen.getByRole('switch', { name: `Enable ${provider} OAuth` })
      )
      await user.type(
        screen.getByRole('textbox', { name: 'Client ID' }),
        'client'
      )
      await user.click(screen.getByRole('button', { name: 'Save' }))
      await waitFor(() => expect(saveBar()).not.toBeInTheDocument())
      expect(vi.mocked(api.put).mock.calls.map(([, body]) => body)).toEqual([
        { key: idKey, value: 'client' },
        { key: switchKey, value: true },
      ])
    }
  )

  it('does nothing when Enter is pressed in an unchanged form', async () => {
    const discovery = vi.spyOn(axios, 'create')
    const infoToast = vi.spyOn(toast, 'info')
    const user = userEvent.setup()
    await renderSettings({
      GitHubOAuthEnabled: true,
      'oidc.well_known': 'provider.example.com/discovery',
    })
    await user.type(
      screen.getByRole('textbox', { name: 'Client ID' }),
      '{Enter}'
    )

    expect(infoToast).not.toHaveBeenCalled()
    expect(discovery).not.toHaveBeenCalled()
    expect(api.put).not.toHaveBeenCalled()
  })

  it('allows disabling OIDC even when its saved discovery URL is invalid', async () => {
    const user = userEvent.setup()
    await renderSettings({
      'oidc.enabled': true,
      'oidc.well_known': 'provider.example.com/discovery',
    })
    await user.click(screen.getByRole('tab', { name: 'OIDC' }))
    await user.click(screen.getByRole('switch', { name: 'Enable OIDC' }))
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(api.put).toHaveBeenCalledWith('/api/option/', {
        key: 'oidc.enabled',
        value: false,
      })
    )
    expect(api.put).toHaveBeenCalledTimes(1)
  })

  it('opens OIDC and marks an edited invalid URL even when saving from the GitHub tab', async () => {
    const errorToast = vi.spyOn(toast, 'error')
    const user = userEvent.setup()
    await renderSettings()
    await user.click(screen.getByRole('tab', { name: 'OIDC' }))
    await user.click(screen.getByRole('switch', { name: 'Enable OIDC' }))
    await user.type(
      screen.getByRole('textbox', { name: 'Well-Known URL' }),
      'provider.example.com/discovery'
    )
    await user.click(screen.getByRole('tab', { name: 'GitHub' }))
    await user.click(screen.getByRole('button', { name: 'Save' }))

    const url = await screen.findByRole('textbox', { name: 'Well-Known URL' })
    expect(url).toHaveAttribute('aria-invalid', 'true')
    expect(url).toHaveAccessibleDescription(
      expect.stringContaining(
        'Well-Known URL must start with http:// or https://'
      )
    )
    expect(api.put).not.toHaveBeenCalled()
    expect(errorToast).not.toHaveBeenCalled()
  })

  it('validates the saved discovery URL before enabling OIDC', async () => {
    const user = userEvent.setup()
    await renderSettings({
      'oidc.well_known': 'provider.example.com/discovery',
    })
    await user.click(screen.getByRole('tab', { name: 'OIDC' }))
    await user.click(screen.getByRole('switch', { name: 'Enable OIDC' }))
    await user.click(screen.getByRole('button', { name: 'Save' }))

    expect(
      screen.getByRole('textbox', { name: 'Well-Known URL' })
    ).toHaveAttribute('aria-invalid', 'true')
    expect(api.put).not.toHaveBeenCalled()
  })

  it('keeps Save disabled during discovery and persists the discovered endpoints', async () => {
    const client = axios.create()
    const response = {
      data: {
        authorization_endpoint: 'https://provider.example.com/authorize',
        token_endpoint: 'https://provider.example.com/token',
        userinfo_endpoint: 'https://provider.example.com/userinfo',
      },
    }
    let finishDiscovery!: (value: typeof response) => void
    const get = vi.spyOn(client, 'get').mockImplementation(
      () =>
        new Promise((resolve) => {
          finishDiscovery = resolve
        })
    )
    vi.spyOn(axios, 'create').mockReturnValue(client)
    const user = userEvent.setup()
    await renderSettings()
    await user.click(screen.getByRole('tab', { name: 'OIDC' }))
    await user.click(screen.getByRole('switch', { name: 'Enable OIDC' }))
    await user.type(
      screen.getByRole('textbox', { name: 'Well-Known URL' }),
      'https://provider.example.com/discovery'
    )
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(get).toHaveBeenCalledWith('https://provider.example.com/discovery')
    )
    expect(saveBar()).toHaveTextContent('Saving...')
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Undo' })).toBeDisabled()
    expect(api.put).not.toHaveBeenCalled()
    finishDiscovery(response)
    await waitFor(() => expect(api.put).toHaveBeenCalledTimes(5))
    expect(api.put).toHaveBeenCalledWith('/api/option/', {
      key: 'oidc.authorization_endpoint',
      value: response.data.authorization_endpoint,
    })
    expect(api.put).toHaveBeenCalledWith('/api/option/', {
      key: 'oidc.token_endpoint',
      value: response.data.token_endpoint,
    })
    expect(api.put).toHaveBeenCalledWith('/api/option/', {
      key: 'oidc.user_info_endpoint',
      value: response.data.userinfo_endpoint,
    })
    // The server refuses to turn it on before the rest is stored.
    expect(api.put).toHaveBeenLastCalledWith('/api/option/', {
      key: 'oidc.enabled',
      value: true,
    })
    await waitFor(() => expect(saveBar()).not.toBeInTheDocument())
  })

  it.each(['zh', 'zh-TW'])(
    'uses the Well-Known technical term in %s validation',
    async (language) => {
      await testI18n.changeLanguage(language)
      const user = userEvent.setup()
      await renderSettings()
      await user.click(screen.getByRole('tab', { name: 'OIDC' }))
      await user.click(
        screen.getByRole('switch', { name: testI18n.t('Enable OIDC') })
      )
      await user.type(
        screen.getByRole('textbox', { name: 'Well-Known URL' }),
        'invalid'
      )
      await user.click(screen.getByRole('button', { name: testI18n.t('Save') }))

      const url = screen.getByRole('textbox', { name: 'Well-Known URL' })
      expect(url).toHaveAccessibleDescription(
        expect.stringContaining('Well-Known URL')
      )
      expect(url).not.toHaveAccessibleDescription(
        expect.stringContaining('知名')
      )
    }
  )

  it('keeps edits available for retry when OIDC discovery fails', async () => {
    const client = axios.create()
    const get = vi
      .spyOn(client, 'get')
      .mockRejectedValue(new Error('OIDC unavailable'))
    vi.spyOn(axios, 'create').mockReturnValue(client)
    const errorToast = vi.spyOn(toast, 'error')
    const user = userEvent.setup()
    await renderSettings()
    await user.click(screen.getByRole('tab', { name: 'OIDC' }))
    await user.click(screen.getByRole('switch', { name: 'Enable OIDC' }))
    await user.type(
      screen.getByRole('textbox', { name: 'Well-Known URL' }),
      'https://provider.example.com/discovery'
    )
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(errorToast).toHaveBeenCalledTimes(1))
    expect(api.put).not.toHaveBeenCalled()
    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Undo' })).toBeEnabled()
    expect(screen.getByRole('textbox', { name: 'Well-Known URL' })).toHaveValue(
      'https://provider.example.com/discovery'
    )
    get.mockResolvedValue({ data: {} })
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(api.put).toHaveBeenCalledWith('/api/option/', {
        key: 'oidc.well_known',
        value: 'https://provider.example.com/discovery',
      })
    )
  })
})

it('keeps an edited OAuth field on refresh, then Undo reads the latest server value', async () => {
  const user = userEvent.setup()
  const view = render(
    <Fixture
      values={{ GoogleOAuthEnabled: true, 'google.client_id': 'initial' }}
    />
  )
  await user.click(screen.getByRole('tab', { name: 'Google' }))
  const id = screen.getByRole('textbox', { name: 'Client ID' })
  await user.clear(id)
  await user.type(id, 'draft')
  view.rerender(
    <Fixture
      values={{ GoogleOAuthEnabled: true, 'google.client_id': 'new-default' }}
    />
  )
  expect(id).toHaveValue('draft')
  await user.click(screen.getByRole('button', { name: 'Undo' }))
  expect(id).toHaveValue('new-default')
  expect(saveBar()).toBeNull()
  expect(api.put).not.toHaveBeenCalled()
})
