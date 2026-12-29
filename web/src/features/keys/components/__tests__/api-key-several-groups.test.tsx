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
import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import type { MarketKeyDraft } from '../../lib/market-key-draft'
import { apiKeySchema, type ApiKey } from '../../types'
import { ApiKeysMutateDrawer } from '../api-keys-mutate-drawer'
import { ApiKeysProvider } from '../api-keys-provider'

const i18n = createInstance()
await i18n.init({
  lng: 'en',
  resources: { en: { translation: {} } },
  initAsync: false,
})
let client: QueryClient

const saved = apiKeySchema.parse({
  id: 7,
  name: 'Old key',
  key: 'masked-credential',
  settings_version: 17,
  status: 1,
  remain_quota: 0,
  used_quota: 0,
  unlimited_quota: true,
  expired_time: -1,
  created_time: 1,
  accessed_time: 1,
  group: 'a',
  model_limits_enabled: false,
})
const severalGroups = apiKeySchema.parse({
  ...saved,
  group: 'auto',
  routing_strategy: 'per_model',
  auto_groups: ['a', 'b'],
  group_routes: [
    { group: 'a', all: true, models: [] },
    { group: 'b', all: true, models: ['shared'] },
  ],
})
const offered: Record<string, string[]> = {
  a: ['only-a', 'shared'],
  b: ['only-b', 'shared'],
  c: ['only-c'],
}

function openEditor({
  entry,
  draft,
  max,
}: { entry?: ApiKey; draft?: MarketKeyDraft; max?: number } = {}) {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/user/self/groups') {
      const group = (ratio: number, label: string) => ({
        ratio,
        desc: '',
        catalog: { label, platform: 'openai' },
      })
      return {
        data: {
          success: true,
          data: {
            a: group(1, 'Group One'),
            b: group(0.5, 'Group Two'),
            c: group(2, 'Group Three'),
          },
        },
      }
    }
    if (url === '/api/token/7') return { data: { success: true, data: entry } }
    if (url === '/api/status') {
      return { data: { success: true, data: { max_token_groups: max ?? 5 } } }
    }
    throw new Error(`Unexpected GET: ${url}`)
  })
  const post = vi.spyOn(api, 'post').mockImplementation(async (url, input) => {
    if (url === '/api/token/models') {
      const { group } = input as { group: string }
      return { data: { success: true, data: offered[group] } }
    }
    if (url !== '/api/token/') throw new Error(`Unexpected POST: ${url}`)
    return { data: { success: true } }
  })
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <ApiKeysProvider>
          <ApiKeysMutateDrawer
            open
            currentRow={entry}
            draft={draft}
            onOpenChange={vi.fn()}
          />
        </ApiKeysProvider>
      </QueryClientProvider>
    </I18nextProvider>
  )
  return { post, put, user: userEvent.setup() }
}

type User = ReturnType<typeof userEvent.setup>

async function chooseGroup(user: User, name: string, action: string) {
  const list = await screen.findByRole('group', { name: 'Groups' })
  await user.click(within(list).getByRole('button', { name }))
  await user.click(
    within(screen.getByRole('region', { name: 'Group preview' })).getByRole(
      'button',
      { name: action }
    )
  )
}
const severalButton = () =>
  screen.findByRole('button', { name: 'Several groups' })

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
})
afterEach(() => {
  cleanup()
  client.clear()
  vi.restoreAllMocks()
})

test('creates a key from two groups and saves the group chosen for their shared model', async () => {
  const { user, post } = openEditor()
  await user.type(await screen.findByLabelText('Token Name'), 'Both')
  await user.click(await severalButton())
  await chooseGroup(user, 'Group One', 'Add this group')
  const create = screen.getByRole('button', { name: 'Create' })
  expect(create).toBeDisabled()
  await chooseGroup(user, 'Group Two', 'Add this group')
  const choice = await screen.findByLabelText('Group for shared')
  expect(choice).toHaveValue('a')
  expect(screen.queryByLabelText('Group for only-a')).not.toBeInTheDocument()
  await user.selectOptions(choice, 'b')
  await user.click(create)
  expect(post).toHaveBeenLastCalledWith('/api/token/', {
    name: 'Both',
    routing_strategy: 'per_model',
    group_routes: [
      { group: 'a', all: true, models: [] },
      { group: 'b', all: true, models: ['shared'] },
    ],
    remain_quota: 0,
    unlimited_quota: true,
    expired_time: -1,
    model_limits_enabled: false,
    model_limits: '',
    allow_ips: '',
    allow_user_quota_query: true,
  })
})

test('one click moves every shared model to the lowest rate', async () => {
  const { user } = openEditor()
  await user.click(await severalButton())
  await chooseGroup(user, 'Group One', 'Add this group')
  await chooseGroup(user, 'Group Two', 'Add this group')
  await screen.findByLabelText('Group for shared')
  await user.click(
    screen.getByRole('button', { name: 'Use the lowest rate for all' })
  )
  expect(screen.getByLabelText('Group for shared')).toHaveValue('b')
})

test('a restricted group without a model blocks saving and says which group', async () => {
  const { user } = openEditor({ entry: severalGroups })
  await user.selectOptions(
    await screen.findByLabelText('Models from Group Two'),
    'some'
  )
  expect(
    await screen.findByText('Select at least one model for group Group Two')
  ).toBeVisible()
  expect(screen.getByRole('button', { name: 'Save changes' })).toBeDisabled()
})

test('renaming a key with several groups does not resend its groups', async () => {
  const { user, put } = openEditor({ entry: severalGroups })
  expect(await screen.findByLabelText('Group for shared')).toHaveValue('b')
  await user.type(screen.getByLabelText('Token Name'), ' 2')
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  expect(put).toHaveBeenCalledExactlyOnceWith('/api/token/', {
    id: 7,
    expected_version: 17,
    name: 'Old key 2',
  })
})

test('switching a restricted key to several groups keeps its models and drops the old limit', async () => {
  const { user, put } = openEditor({
    entry: {
      ...saved,
      model_limits_enabled: true,
      model_limits: 'only-a',
      auto_transfer: true,
    },
  })
  await user.click(await severalButton())
  await chooseGroup(user, 'Group Two', 'Add this group')
  expect(screen.getByLabelText('Models from Group One')).toHaveValue('some')
  expect(
    screen.queryByRole('switch', { name: 'Model limits enabled' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('switch', { name: 'Allow automatic group transfer' })
  ).not.toBeInTheDocument()
  const submit = screen.getByRole('button', { name: 'Save changes' })
  await vi.waitFor(() => expect(submit).toBeEnabled())
  await user.click(submit)
  expect(put).toHaveBeenCalledExactlyOnceWith('/api/token/', {
    id: 7,
    expected_version: 17,
    routing_strategy: 'per_model',
    group_routes: [
      { group: 'a', all: false, models: ['only-a'] },
      { group: 'b', all: true, models: [] },
    ],
    model_limits_enabled: false,
    auto_transfer: false,
  })
})

test('a key with several groups can return to one group', async () => {
  const { user, put } = openEditor({ entry: severalGroups })
  await user.click(await screen.findByRole('button', { name: 'One group' }))
  const submit = screen.getByRole('button', { name: 'Save changes' })
  expect(submit).toBeDisabled()
  await chooseGroup(user, 'Group Two', 'Use this group')
  await user.click(submit)
  expect(put).toHaveBeenCalledExactlyOnceWith('/api/token/', {
    id: 7,
    expected_version: 17,
    group: 'b',
  })
})

test('stops adding groups at the limit set by the operator', async () => {
  const { user } = openEditor({ entry: severalGroups, max: 2 })
  await screen.findByLabelText('Group for shared')
  const list = screen.getByRole('group', { name: 'Groups' })
  await user.click(within(list).getByRole('button', { name: 'Group Three' }))
  const preview = within(screen.getByRole('region', { name: 'Group preview' }))
  expect(preview.getByRole('button', { name: 'Add this group' })).toBeDisabled()
  expect(preview.getByText('A key can use at most 2 groups')).toBeVisible()
})

test('a model draft from the market must be tied to a group before adding more groups', async () => {
  const { user } = openEditor({ draft: { model: 'only-a' } })
  const several = await severalButton()
  expect(several).toBeDisabled()
  await chooseGroup(user, 'Group One', 'Use this group')
  await vi.waitFor(() => expect(several).toBeEnabled())
  await user.click(several)
  expect(screen.getByLabelText('Models from Group One')).toHaveValue('some')
})
