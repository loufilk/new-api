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
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import {
  saveBar,
  SettingsPageFixture,
} from '../../../__tests__/settings-page-fixture'
import { ClaudeSettingsCard } from '../../claude-settings-card'
import { GeminiSettingsCard } from '../../gemini-settings-card'
import { GlobalSettingsCard } from '../../global-settings-card'

let client: QueryClient

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel/models_enabled') {
      return { data: { success: true, data: ['claude-opus', 'gemini-pro'] } }
    }
    if (url === '/api/ratio_sync/channels') {
      const channel = { base_url: 'https://example.com', status: 1 }
      return {
        data: {
          success: true,
          data: [
            { ...channel, id: 3, name: 'First' },
            { ...channel, id: 5, name: 'Second' },
            { ...channel, id: -100, name: 'Official price list' },
          ],
        },
      }
    }
    return { data: { success: true, data: [] } }
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.restoreAllMocks()
})

const page = (card: ReactElement) => (
  <QueryClientProvider client={client}>
    <SettingsPageFixture>{card}</SettingsPageFixture>
  </QueryClientProvider>
)

const claude = (values: { headers?: string; maxTokens?: string } = {}) =>
  page(
    <ClaudeSettingsCard
      defaultValues={{
        claude: {
          model_headers_settings: values.headers ?? '{}',
          default_max_tokens: values.maxTokens ?? '{"default":8192}',
          thinking_adapter_enabled: true,
          thinking_adapter_budget_tokens_percentage: 0.8,
        },
      }}
    />
  )

const gemini = (values: {
  safety?: string
  versions?: string
  images?: string
}) =>
  page(
    <GeminiSettingsCard
      defaultValues={{
        gemini: {
          safety_settings: values.safety ?? '{"default":"OFF"}',
          version_settings: values.versions ?? '{"default":"v1beta"}',
          supported_imagine_models: values.images ?? '[]',
          thinking_adapter_enabled: false,
          thinking_adapter_budget_tokens_percentage: 0.6,
          function_call_thought_signature_enabled: true,
          remove_function_response_id_enabled: true,
        },
      }}
    />
  )

const global = (rule: string, skipped = '[]') =>
  page(
    <GlobalSettingsCard
      defaultValues={{
        PublicModelOwnedBy: 'chuanapi',
        global: {
          pass_through_request_enabled: false,
          thinking_model_blacklist: skipped,
          chat_completions_to_responses_policy: rule,
        },
        general_setting: {
          ping_interval_enabled: false,
          ping_interval_seconds: 60,
        },
      }}
    />
  )

const setting = (name: string) => within(screen.getByRole('group', { name }))
const save = () => userEvent.click(screen.getByRole('button', { name: 'Save' }))
const saved = () =>
  vi
    .mocked(api.put)
    .mock.calls.map(([, body]) => body as { key: string; value: unknown })
const toggleFor = (name: string) => {
  const label = screen.getByText(name, { selector: 'label' })
  const row = label.parentElement as HTMLElement
  return within(row).getByRole('button')
}

describe('settings that are stored as code', () => {
  it('saves the rows as the code the server reads', async () => {
    const user = userEvent.setup()
    render(claude())
    const tokens = setting('Default Max Tokens')
    await user.click(tokens.getByRole('button', { name: 'Add model' }))
    // An empty row is no change yet.
    expect(saveBar()).not.toBeInTheDocument()
    await user.type(
      tokens.getByRole('combobox', { name: 'Model 2' }),
      'claude-opus'
    )
    await user.type(
      tokens.getByRole('textbox', { name: 'Max Tokens 2' }),
      '4096'
    )
    const headers = setting('Request Header Overrides')
    await user.click(headers.getByRole('button', { name: 'Add header' }))
    await user.type(
      headers.getByRole('combobox', { name: 'Model 1' }),
      'claude-opus'
    )
    await user.type(
      headers.getByRole('textbox', { name: 'Header 1' }),
      'anthropic-beta'
    )
    await user.type(headers.getByRole('textbox', { name: 'Value 1' }), 'a, b')
    await save()
    await waitFor(() => expect(saveBar()).not.toBeInTheDocument())
    expect(saved()).toEqual([
      {
        key: 'claude.model_headers_settings',
        value: '{"claude-opus":{"anthropic-beta":["a","b"]}}',
      },
      {
        key: 'claude.default_max_tokens',
        value: '{"default":8192,"claude-opus":4096}',
      },
    ])
  })

  it('has nothing to save after a value is typed back or undone', async () => {
    const user = userEvent.setup()
    render(claude({ maxTokens: '{"default":8192,"claude-opus":4096}' }))
    const field = setting('Default Max Tokens').getByRole('textbox', {
      name: 'Max Tokens 2',
    })
    await user.type(field, '0')
    expect(saveBar()).toBeInTheDocument()
    await user.type(field, '{Backspace}')
    expect(saveBar()).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Delete row 2' }))
    expect(field).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Undo' }))
    expect(screen.getByRole('textbox', { name: 'Max Tokens 2' })).toHaveValue(
      '4096'
    )
  })

  it('points at the rows that have to be corrected and saves nothing', async () => {
    const user = userEvent.setup()
    render(claude({ maxTokens: '{"default":8192,"claude-opus":4096}' }))
    const tokens = setting('Default Max Tokens')
    await user.click(tokens.getByRole('button', { name: 'Add model' }))
    const model = tokens.getByRole('combobox', { name: 'Model 3' })
    await user.type(model, 'claude-opus')
    await user.type(tokens.getByRole('textbox', { name: 'Max Tokens 3' }), '8k')
    await save()
    expect(
      await screen.findByText('Each model can only be listed once.')
    ).toBeVisible()
    expect(model).toBeInvalid()
    expect(tokens.getByRole('textbox', { name: 'Max Tokens 3' })).toBeInvalid()
    expect(
      tokens.getByRole('textbox', { name: 'Max Tokens: All other models' })
    ).toBeValid()
    expect(api.put).not.toHaveBeenCalled()

    await user.clear(model)
    await user.type(model, 'claude-haiku')
    expect(
      await screen.findByText('Enter whole numbers, 0 or more.')
    ).toBeVisible()
  })

  it('offers the code, and keeps showing it while it is being corrected', async () => {
    const user = userEvent.setup()
    render(claude())
    await user.click(toggleFor('Default Max Tokens'))
    const code = screen.getByRole('textbox', { name: 'Default Max Tokens' })
    fireEvent.input(code, { target: { value: '{"default": 8192, "a": ' } })
    expect(toggleFor('Default Max Tokens')).toBeDisabled()
    await save()
    await waitFor(() => expect(code).toBeInvalid())
    expect(api.put).not.toHaveBeenCalled()

    fireEvent.input(code, { target: { value: '{"default": 8192, "a": 1}' } })
    expect(code).toBeInTheDocument()
    await user.click(toggleFor('Default Max Tokens'))
    expect(
      setting('Default Max Tokens').getByRole('combobox', { name: 'Model 2' })
    ).toHaveValue('a')
    await save()
    await waitFor(() =>
      expect(saved()).toEqual([
        { key: 'claude.default_max_tokens', value: '{"default":8192,"a":1}' },
      ])
    )
  })

  it('shows stored code a form cannot show completely', () => {
    render(claude({ headers: '{"claude-opus":{"x-a":"no list"}}' }))
    expect(
      screen.getByRole('textbox', { name: 'Request Header Overrides' })
    ).toHaveValue(
      JSON.stringify({ 'claude-opus': { 'x-a': 'no list' } }, null, 2)
    )
    expect(toggleFor('Request Header Overrides')).toBeDisabled()
    expect(screen.getByText(/The form cannot show this code/)).toBeVisible()
  })

  it('keeps an edited row when the settings are loaded again', async () => {
    const user = userEvent.setup()
    const view = render(claude())
    const tokens = setting('Default Max Tokens')
    await user.click(tokens.getByRole('button', { name: 'Add model' }))
    await user.type(tokens.getByRole('combobox', { name: 'Model 2' }), 'mine')
    view.rerender(claude({ maxTokens: '{"default":100}' }))
    expect(tokens.getByRole('combobox', { name: 'Model 2' })).toHaveValue(
      'mine'
    )
    await user.click(screen.getByRole('button', { name: 'Undo' }))
    expect(
      tokens.queryByRole('combobox', { name: 'Model 2' })
    ).not.toBeInTheDocument()
    expect(
      tokens.getByRole('textbox', { name: 'Max Tokens: All other models' })
    ).toHaveValue('100')
  })
})

describe('Gemini settings', () => {
  it('saves a level for one category and returns it to the general one', async () => {
    const user = userEvent.setup()
    render(gemini({ safety: '{"default":"OFF","OTHER":"BLOCK_NONE"}' }))
    const levels = setting('Safety Settings')
    expect(levels.getByRole('combobox', { name: 'OTHER' })).toHaveValue(
      'BLOCK_NONE'
    )
    const harassment = levels.getByRole('combobox', { name: 'Harassment' })
    expect(harassment).toHaveDisplayValue('Same as all others (Filter off)')
    await user.selectOptions(harassment, 'Block high risk only')
    await save()
    await waitFor(() =>
      expect(saved()).toEqual([
        {
          key: 'gemini.safety_settings',
          value:
            '{"default":"OFF","OTHER":"BLOCK_NONE","HARM_CATEGORY_HARASSMENT":"BLOCK_ONLY_HIGH"}',
        },
      ])
    )
    await user.selectOptions(harassment, '')
    expect(harassment).toHaveDisplayValue('Same as all others (Filter off)')
  })

  it('needs a version for every listed model', async () => {
    const user = userEvent.setup()
    render(gemini({}))
    const versions = setting('Version Overrides')
    await user.click(versions.getByRole('button', { name: 'Add model' }))
    await user.type(
      versions.getByRole('combobox', { name: 'Model 2' }),
      'gemini-1.0-pro'
    )
    await save()
    const version = versions.getByRole('combobox', { name: 'Version 2' })
    await waitFor(() => expect(version).toBeInvalid())
    expect(api.put).not.toHaveBeenCalled()
    await user.selectOptions(version, 'v1')
    await save()
    await waitFor(() =>
      expect(saved()).toEqual([
        {
          key: 'gemini.version_settings',
          value: '{"default":"v1beta","gemini-1.0-pro":"v1"}',
        },
      ])
    )
  })

  it('saves one model per line and leaves out empty lines', async () => {
    const user = userEvent.setup()
    render(gemini({ images: '["gemini-a"]' }))
    const models = screen.getByRole('textbox', {
      name: 'Supported Imagine Models',
    })
    await user.type(models, '{Enter}{Enter} gemini-b ')
    expect(models).toHaveValue('gemini-a\n\n gemini-b ')
    await save()
    await waitFor(() =>
      expect(saved()).toEqual([
        {
          key: 'gemini.supported_imagine_models',
          value: '["gemini-a","gemini-b"]',
        },
      ])
    )
  })
})

describe('the rule for converting chat requests', () => {
  it('shows its settings once it is on and saves the chosen channels', async () => {
    const user = userEvent.setup()
    render(global('{"enabled":false,"all_channels":true,"later_added":1}'))
    const rule = setting('Conversion rule')
    expect(rule.queryByRole('textbox')).not.toBeInTheDocument()
    await user.click(
      rule.getByRole('switch', { name: 'Convert chat requests' })
    )
    expect(rule.getByText(/No model is listed yet/)).toBeVisible()
    await user.type(
      rule.getByRole('textbox', { name: 'Models to convert' }),
      '^gpt-5'
    )
    await user.selectOptions(
      rule.getByRole('combobox', { name: 'Channels to convert' }),
      'Selected channels'
    )
    expect(rule.getByText(/No channel is selected yet/)).toBeVisible()
    await user.click(rule.getByRole('combobox', { name: 'Channels' }))
    expect(
      screen.queryByRole('option', { name: /Official price list/ })
    ).not.toBeInTheDocument()
    await user.click(await screen.findByRole('option', { name: /Second/ }))
    await user.keyboard('{Escape}')
    await save()
    await waitFor(() =>
      expect(saved()).toEqual([
        {
          key: 'global.chat_completions_to_responses_policy',
          value:
            '{"enabled":true,"all_channels":false,"later_added":1,"channel_ids":[5],"model_patterns":["^gpt-5"]}',
        },
      ])
    )
  })

  it('keeps channels that no longer exist until they are removed', async () => {
    render(
      global(
        '{"enabled":true,"channel_ids":[3,99],"model_patterns":["^gpt-5"]}'
      )
    )
    const rule = setting('Conversion rule')
    expect(await rule.findByText('First (#3)')).toBeVisible()
    expect(rule.getByText('#99')).toBeVisible()
    expect(saveBar()).not.toBeInTheDocument()
  })
})

it('does not discard either duplicate model entry when opening stored JSON', () => {
  const raw = '{"m":"v1alpha","m":"v1beta"}'
  render(gemini({ versions: raw }))
  const code = screen.getByRole('textbox', { name: 'Version Overrides' })
  expect(code).toHaveValue(raw)
})
