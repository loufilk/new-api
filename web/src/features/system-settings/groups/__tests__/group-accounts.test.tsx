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
import { act, cleanup, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { GroupAccounts } from '../group-accounts'
import {
  accountsData,
  conflict,
  group,
  groupsData,
  renderSettings,
  serve,
} from './fixtures'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

const ratesURL = '/api/option/user-group-pricing'

function accountState(rules: Record<string, string>, revision: number) {
  return {
    '/api/option/group-entitlements/11': { revision: 7, groups: ['private'] },
    [ratesURL]: {
      revision,
      enabled: true,
      rules: Object.entries(rules).map(([group, ratio]) => ({ group, ratio })),
      available_groups: [
        { group: 'default', inherited_ratio: 1 },
        { group: 'gpt-main', inherited_ratio: 0.35 },
        { group: 'private', inherited_ratio: 1 },
      ],
    },
  }
}

async function openAlice(server: Parameters<typeof serve>[0]) {
  serve(server)
  const { user } = renderSettings(<GroupAccounts data={server.groups} />)
  await user.click(await screen.findByRole('button', { name: 'Edit alice' }))
  const drawer = within(await screen.findByRole('dialog'))
  const rate = async (name: string) =>
    drawer.findByRole('textbox', { name: `Personal rate for ${name}` })
  return { user, drawer, rate }
}

it('an emptied rate returns to the group rate, and revisions are chained', async () => {
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValueOnce({ data: { success: true, data: { revision: 5 } } })
    .mockResolvedValueOnce({ data: { success: true, data: { revision: 6 } } })
  const { user, drawer, rate } = await openAlice({
    groups: groupsData(),
    other: accountState({ 'gpt-main': '0.3' }, 4),
  })
  await user.clear(await rate('GPT main'))
  await user.type(await rate('Private line'), '0.5')
  await user.click(drawer.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(2))
  expect(put.mock.calls).toEqual([
    [
      ratesURL,
      { user_id: 11, group: 'gpt-main', ratio: null, expected_revision: 4 },
    ],
    [
      ratesURL,
      { user_id: 11, group: 'private', ratio: '0.5', expected_revision: 5 },
    ],
  ])
})

it('saving again after a failure sends only what did not reach the server', async () => {
  const server = {
    groups: groupsData(),
    other: accountState({}, 1),
  }
  const { user, drawer, rate } = await openAlice(server)
  await user.type(await rate('GPT main'), '0.3')
  await user.type(await rate('Private line'), '0.5')
  const put = vi
    .spyOn(api, 'put')
    .mockImplementationOnce(async () => {
      server.other = accountState({ 'gpt-main': '0.3' }, 2)
      return { data: { success: true, data: { revision: 2 } } }
    })
    .mockRejectedValueOnce(new Error('connection lost'))
    .mockResolvedValue({ data: { success: true, data: { revision: 3 } } })
  await user.click(drawer.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(2))
  expect(await rate('Private line')).toHaveValue('0.5')
  await waitFor(() =>
    expect(drawer.getByRole('button', { name: 'Save' })).toBeEnabled()
  )
  await user.click(drawer.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(3))
  expect(put).toHaveBeenLastCalledWith(ratesURL, {
    user_id: 11,
    group: 'private',
    ratio: '0.5',
    expected_revision: 2,
  })
})

it('an invalid rate cannot be saved', async () => {
  const { user, drawer, rate } = await openAlice({
    groups: groupsData(),
    other: accountState({}, 1),
  })
  await user.type(await rate('GPT main'), '1e3')
  expect(await rate('GPT main')).toBeInvalid()
  expect(drawer.getByRole('button', { name: 'Save' })).toBeDisabled()
})

it.each([
  { change: 'revocation', edit: 'Second', latest: [], expected: ['second'] },
  {
    change: 'grant',
    edit: 'Private line',
    latest: ['private', 'second'],
    expected: ['second'],
  },
])(
  'keeps another administrator’s $change when retrying an edit to $edit',
  async ({ edit, latest, expected }) => {
    const groups = groupsData()
    groups.groups.push(group('second', { label: 'Second', access: 'granted' }))
    const server = { groups, other: accountState({}, 1) }
    const { user, drawer } = await openAlice(server)
    await user.click(await drawer.findByRole('checkbox', { name: edit }))
    const put = vi
      .spyOn(api, 'put')
      .mockImplementationOnce(async () => {
        server.other['/api/option/group-entitlements/11'] = {
          revision: 8,
          groups: latest,
        }
        throw conflict
      })
      .mockResolvedValue({ data: { success: true, data: { revision: 9 } } })
    await user.click(drawer.getByRole('button', { name: 'Save' }))
    await drawer.findByText(/This account changed while you were editing/)
    expect(
      drawer.getByRole('checkbox', { name: 'Private line' })
    ).not.toBeChecked()
    expect(drawer.getByRole('checkbox', { name: 'Second' })).toBeChecked()
    await user.click(drawer.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(put).toHaveBeenCalledTimes(2))
    expect(put).toHaveBeenLastCalledWith('/api/option/group-entitlements/11', {
      revision: 8,
      groups: expected,
    })
  }
)

it('drops the hidden draft rate when a new grant is undone', async () => {
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true, data: { revision: 2 } } })
  const other = accountState({}, 1)
  other['/api/option/group-entitlements/11'].groups = []
  other[ratesURL].available_groups = other[ratesURL].available_groups.filter(
    (item) => item.group !== 'private'
  )
  const { user, drawer, rate } = await openAlice({
    groups: groupsData(),
    other,
  })
  const toggle = await drawer.findByRole('checkbox', { name: 'Private line' })
  await user.click(toggle)
  await user.type(await rate('Private line'), '0')
  await user.click(toggle)
  expect(
    drawer.queryByRole('textbox', { name: 'Personal rate for Private line' })
  ).toBeNull()
  await user.type(await rate('GPT main'), '0.4')
  await user.click(drawer.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(put).toHaveBeenCalled())
  expect(put.mock.calls).toEqual([
    [ratesURL, expect.objectContaining({ group: 'gpt-main' })],
  ])
})

it('lists groups as separate tags instead of one line that widens the table', async () => {
  const groups = groupsData()
  serve({
    groups,
    accounts: {
      ...accountsData,
      accounts: [
        {
          ...accountsData.accounts[0],
          rates: { default: 0.9, 'gpt-main': 0.3 },
        },
      ],
    },
  })
  renderSettings(<GroupAccounts data={groups} />)
  await screen.findByRole('button', { name: 'Edit alice' })
  for (const text of ['Private line', 'default 0.9×', 'GPT main 0.3×']) {
    const tags = screen.getAllByText(text)
    // Phones show them below the name, wider screens in their own column.
    expect(tags).toHaveLength(2)
    for (const tag of tags) expect(tag.closest('.truncate')).toBeNull()
  }
})

it('asks before closing with unsaved edits', async () => {
  const put = vi.spyOn(api, 'put')
  const { user, drawer, rate } = await openAlice({
    groups: groupsData(),
    other: accountState({}, 1),
  })
  await user.type(await rate('GPT main'), '0.3')
  await user.click(drawer.getByRole('button', { name: 'Cancel' }))
  const question = within(await screen.findByRole('alertdialog'))
  await user.click(question.getByRole('button', { name: 'Cancel' }))
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  expect(await rate('GPT main')).toHaveValue('0.3')

  await user.click(drawer.getByRole('button', { name: 'Cancel' }))
  await user.click(
    within(await screen.findByRole('alertdialog')).getByRole('button', {
      name: 'Discard',
    })
  )
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(put).not.toHaveBeenCalled()
})

it('closes at once when nothing was edited', async () => {
  const { user, drawer, rate } = await openAlice({
    groups: groupsData(),
    other: accountState({}, 1),
  })
  await rate('GPT main')
  await user.click(drawer.getByRole('button', { name: 'Cancel' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
})

it('submits grants, rate removal and a free rate together against both revisions', async () => {
  const put = vi.spyOn(api, 'put').mockResolvedValue({
    data: { success: true, data: { revision: 8, pricing_revision: 5 } },
  })
  const { user, drawer, rate } = await openAlice({
    groups: groupsData(),
    accounts: { ...accountsData, atomic_account_updates: true },
    other: accountState({ 'gpt-main': '0.3' }, 4),
  })
  await user.click(
    await drawer.findByRole('checkbox', { name: 'Private line' })
  )
  await user.clear(await rate('GPT main'))
  await user.type(await rate('default'), '0')
  await user.click(drawer.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
  expect(put).toHaveBeenCalledWith('/api/option/groups/accounts/11', {
    revision: 7,
    pricing_revision: 4,
    groups: [],
    rates: [
      { group: 'gpt-main', ratio: null },
      { group: 'default', ratio: '0' },
    ],
  })
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
})

it('keeps a rejected atomic edit and retries only after loading fresh revisions', async () => {
  const server = {
    groups: groupsData(),
    accounts: { ...accountsData, atomic_account_updates: true },
    other: accountState({}, 4),
  }
  const { user, drawer, rate } = await openAlice(server)
  const put = vi
    .spyOn(api, 'put')
    .mockImplementationOnce(async () => {
      server.other = accountState({ default: '0.9' }, 5)
      server.other['/api/option/group-entitlements/11'].revision = 8
      throw conflict
    })
    .mockResolvedValue({
      data: { success: true, data: { revision: 9, pricing_revision: 6 } },
    })
  await user.type(await rate('GPT main'), '0.45')
  await user.click(
    await drawer.findByRole('checkbox', { name: 'Private line' })
  )
  await user.click(drawer.getByRole('button', { name: 'Save' }))
  expect(await drawer.findByText(/This account changed/)).toBeVisible()
  expect(await rate('GPT main')).toHaveValue('0.45')
  expect(put).toHaveBeenCalledTimes(1)
  await user.click(drawer.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(2))
  expect(put).toHaveBeenLastCalledWith('/api/option/groups/accounts/11', {
    revision: 8,
    pricing_revision: 5,
    groups: [],
    rates: [{ group: 'gpt-main', ratio: '0.45' }],
  })
})

it('keeps unsaved rates during a failed account-list refresh and clears them on permission loss', async () => {
  const groups = groupsData()
  const get = serve({ groups, other: accountState({}, 1) })
  const { user, client } = renderSettings(<GroupAccounts data={groups} />)
  await user.click(await screen.findByRole('button', { name: 'Edit alice' }))
  const rate = await screen.findByRole('textbox', {
    name: 'Personal rate for GPT main',
  })
  await user.type(rate, '0.21')
  const normal = get.getMockImplementation()
  if (!normal) throw new Error('Missing account fixture')
  const refresh = async (status: number) => {
    get.mockImplementation(async (url, config) => {
      if (url === '/api/option/groups/accounts') {
        throw {
          isAxiosError: true,
          response: {
            status,
            data: { message: 'Cannot refresh account list' },
          },
        }
      }
      return normal(url, config)
    })
    await act(() =>
      client.refetchQueries({ queryKey: ['admin-group-accounts'] })
    )
  }
  await refresh(500)
  expect(
    await screen.findByText('Cannot refresh account list')
  ).toBeInTheDocument()
  expect(rate).toBeInTheDocument()
  expect(rate).toHaveValue('0.21')
  await refresh(403)
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(
    screen.queryByRole('button', { name: 'Edit alice' })
  ).not.toBeInTheDocument()
})
