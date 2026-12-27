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
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState, type ReactNode } from 'react'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { AUTH_SECTION_IDS } from '../../auth/sections'
import { CONTENT_SECTION_IDS } from '../../content/sections'
import { MODELS_SECTION_IDS } from '../../models/sections'
import { getOperationsSectionContent } from '../../operations/section-registry'
import { OPERATIONS_SECTION_IDS } from '../../operations/sections'
import { getSecuritySectionContent } from '../../security/section-registry'
import { SECURITY_SECTION_IDS } from '../../security/sections'
import { SITE_SECTION_IDS } from '../../site/sections'
import type { OperationsSettings, SecuritySettings } from '../../types'
import { movedSettingsSection } from '../../utils/moved-sections'
import { SettingsPageProvider } from '../settings-page-context'

const security: SecuritySettings = {
  CheckSensitiveEnabled: false,
  CheckSensitiveOnPromptEnabled: false,
  SensitiveWords: '',
  ModelRequestRateLimitEnabled: false,
  ModelRequestRateLimitCount: 0,
  ModelRequestRateLimitSuccessCount: 1000,
  ModelRequestRateLimitDurationMinutes: 1,
  ModelRequestRateLimitGroup: '',
  'fetch_setting.enable_ssrf_protection': true,
  'fetch_setting.allow_private_ip': false,
  'fetch_setting.domain_filter_mode': false,
  'fetch_setting.ip_filter_mode': false,
  'fetch_setting.domain_list': [],
  'fetch_setting.ip_list': [],
  'fetch_setting.allowed_ports': [],
  'fetch_setting.apply_ip_filter_for_domain': false,
  'token_setting.max_user_tokens': 1000,
}
const operations = {
  EmailProvider: 'smtp',
  QuotaRemindEnabled: true,
  QuotaRemindThreshold: '1000',
  ResendApiKey: '',
  ResendFrom: '',
  SMTPServer: '',
  SMTPPort: '587',
  SMTPAccount: '',
  SMTPFrom: '',
  SMTPToken: '',
} as OperationsSettings

function Page(props: { children: ReactNode }) {
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  return (
    <SettingsPageProvider actionsContainer={actions}>
      <div ref={setActions} />
      {props.children}
    </SettingsPageProvider>
  )
}

afterEach(() => useAuthStore.getState().auth.reset())

test('saving one group keeps unsaved edits in the other group on the page', () => {
  const client = new QueryClient()
  const ui = (settings: SecuritySettings) => (
    <QueryClientProvider client={client}>
      <Page>{getSecuritySectionContent('rate-limit', settings)}</Page>
    </QueryClientProvider>
  )
  const view = render(ui(security))
  const limits = within(screen.getByRole('region', { name: 'Token Limits' }))
  const input = limits.getByRole('spinbutton')
  fireEvent.change(input, { target: { value: '5' } })

  // What a save of the first group does: every option is read again.
  view.rerender(ui({ ...security, ModelRequestRateLimitSuccessCount: 20 }))

  expect(input).toHaveValue(5)
  expect(
    limits.getByRole('button', { name: 'Save token limits' })
  ).toBeEnabled()
  view.rerender(ui({ ...security, 'token_setting.max_user_tokens': 7 }))
  expect(input).toHaveValue(7)
  client.clear()
})

test('addresses of merged pages lead to a page that exists', () => {
  const pages: Record<string, readonly string[]> = {
    auth: AUTH_SECTION_IDS,
    content: CONTENT_SECTION_IDS,
    models: MODELS_SECTION_IDS,
    operations: OPERATIONS_SECTION_IDS,
    security: SECURITY_SECTION_IDS,
    site: SITE_SECTION_IDS,
  }
  for (const [group, section] of [
    ['auth', 'bot-protection'],
    ['auth', 'custom-oauth'],
    ['content', 'account-pool'],
    ['content', 'dashboard'],
    ['content', 'support-email'],
    ['models', 'model-deployment'],
    ['operations', 'alerts'],
    ['operations', 'update-checker'],
    ['security', 'token-limits'],
    ['site', 'notice'],
  ]) {
    expect(pages[group]).not.toContain(section)
    const [, , target, page] = (
      movedSettingsSection(group, section) ?? ''
    ).split('/')
    expect(pages[target], `${group}/${section}`).toContain(page)
  }
  expect(movedSettingsSection('site', 'system-info')).toBeUndefined()
})

test('saving support email on the email page writes only its own settings', async () => {
  useAuthStore.getState().auth.setUser({ id: 7, username: 'owner', role: 100 })
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: Infinity },
      mutations: { retry: false },
    },
  })
  const status = {
    model_test_enabled: false,
    model_test_settings_available: true,
    account_pool_enabled: true,
    google_oauth: true,
  }
  const fingerprint = {
    enabled: false,
    version: 1,
    automatic_enabled: false,
    default_period_secs: 3600,
    daily_budget_quota: 0,
    targets: [],
    catalogue: { groups: [], models_by_group: {}, routes: [] },
  }
  client.setQueryData(['status'], status)
  const support = {
    enabled: false,
    admin_recipients: ['support@example.com'],
    site_origin: 'https://example.com',
    smtp_configured: true,
  }
  client.setQueryData(['system-options'], {
    data: [{ key: 'GroupRatio', value: '{"renamed":1}' }],
  })
  const optionsBefore = client.getQueryData(['system-options'])
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    let data: unknown = { items: [], total: 0 }
    if (url === '/api/support-email/settings') data = { ...support }
    if (url === '/api/status') data = { ...status }
    if (url === '/api/model-tests/settings') data = { ...fingerprint }
    return { data: { success: true, data } }
  })
  const put = vi.spyOn(api, 'put').mockImplementation(async (url, input) => {
    if (typeof input !== 'object' || input === null) {
      throw new Error('Expected a settings object')
    }
    if (
      url === '/api/support-email/settings' &&
      'enabled' in input &&
      typeof input.enabled === 'boolean'
    ) {
      support.enabled = input.enabled
    }
    if (
      url === '/api/model-tests/settings' &&
      'enabled' in input &&
      typeof input.enabled === 'boolean'
    ) {
      status.model_test_enabled = input.enabled
      fingerprint.enabled = input.enabled
      fingerprint.version += 1
    }
    return { data: { success: true } }
  })
  const user = userEvent.setup()
  const ui = () => (
    <QueryClientProvider client={client}>
      <Page>
        {getOperationsSectionContent('email', operations, null, null)}
      </Page>
    </QueryClientProvider>
  )
  const view = render(ui())
  await user.click(
    await screen.findByRole('switch', {
      name: 'Enable support email notifications',
    })
  )
  const supportBlock = within(
    screen.getByRole('region', { name: 'Support email notifications' })
  )
  const save = supportBlock.getByRole('button', { name: 'Save Changes' })
  await user.click(save)
  await waitFor(() => expect(save).toBeDisabled())
  expect(status.model_test_enabled).toBe(false)
  expect(support.enabled).toBe(true)
  expect(client.getQueryData(['status'])).toMatchObject({
    model_test_enabled: false,
    account_pool_enabled: true,
    google_oauth: true,
  })
  expect(client.getQueryData(['system-options'])).toEqual(optionsBefore)
  expect(put).toHaveBeenCalledTimes(1)
  view.unmount()
  client.clear()
})
