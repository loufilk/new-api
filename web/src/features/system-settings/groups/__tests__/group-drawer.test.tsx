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
import { cleanup, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { GroupsSettings } from '..'
import type { GroupRulesOptions } from '../group-rules-model'
import { conflict, group, groupsData, renderSettings, serve } from './fixtures'

const rules: GroupRulesOptions = {
  GroupGroupRatio: '{}',
  'group_ratio_setting.group_special_usable_group': '{}',
  AutoGroups: '[]',
  MaxTokenAutoGroups: '5',
}
const saved = { data: { success: true, data: { revision: 8 } } }

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

async function openGroup(name: string, server = { groups: groupsData() }) {
  serve(server)
  const put = vi.spyOn(api, 'put').mockResolvedValue(saved)
  const { user } = renderSettings(<GroupsSettings rules={rules} />)
  await user.click(
    await screen.findByRole('button', { name: new RegExp(name) })
  )
  const drawer = await screen.findByRole('dialog')
  return { user, put, drawer: within(drawer), server }
}

it('saves the rate, text and accounts of a group in one request', async () => {
  const { user, put, drawer } = await openGroup('^Private line')
  const rate = drawer.getByRole('textbox', { name: 'Rate multiplier' })
  await user.clear(rate)
  await user.type(rate, '0.6')
  await user.click(drawer.getByRole('button', { name: 'Remove alice' }))
  await user.click(drawer.getByRole('button', { name: 'Save' }))

  await waitFor(() => expect(put).toHaveBeenCalledOnce())
  expect(put).toHaveBeenCalledWith(
    '/api/option/groups',
    expect.objectContaining({
      name: 'private',
      revision: 7,
      create: false,
      ratio: 0.6,
      access: 'granted',
      label: 'Private line',
      grant_users: [],
      revoke_users: [11],
    })
  )
})

it('keeps the administrator’s edits when somebody else saved first', async () => {
  const server = { groups: groupsData() }
  const { user, put, drawer } = await openGroup('^GPT main', server)
  const rate = drawer.getByRole('textbox', { name: 'Rate multiplier' })
  await user.clear(rate)
  await user.type(rate, '0.4')
  put.mockRejectedValueOnce(conflict)
  server.groups = groupsData({
    revision: 9,
    groups: [
      group('default'),
      group('gpt-main', { label: 'Renamed elsewhere', ratio: 0.5 }),
    ],
  })
  await user.click(drawer.getByRole('button', { name: 'Save' }))

  await waitFor(() =>
    expect(drawer.getByRole('textbox', { name: 'Display name' })).toHaveValue(
      'Renamed elsewhere'
    )
  )
  expect(rate).toHaveValue('0.4')
  await user.click(drawer.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(2))
  expect(put).toHaveBeenLastCalledWith(
    '/api/option/groups',
    expect.objectContaining({
      revision: 9,
      ratio: 0.4,
      label: 'Renamed elsewhere',
    })
  )
})

it('asks before a change that takes a group away from existing keys', async () => {
  const { user, put, drawer } = await openGroup('^GPT main')
  await user.click(drawer.getByRole('radio', { name: 'Not selectable' }))
  await user.click(drawer.getByRole('button', { name: 'Save' }))
  const confirm = within(await screen.findByRole('alertdialog'))
  expect(
    confirm.getByText('API keys set to this group now: 12')
  ).toBeInTheDocument()
  expect(put).not.toHaveBeenCalled()
  await user.click(confirm.getByRole('button', { name: 'Save' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/option/groups',
      expect.objectContaining({ access: 'assigned' })
    )
  )
})

it('publishes to visitors under the revision of the group save', async () => {
  const { user, put, drawer } = await openGroup('^GPT main')
  await user.click(drawer.getByRole('switch', { name: 'Show to visitors' }))
  const name = drawer.getByRole('textbox', { name: 'Public name' })
  await user.type(name, 'gpt-main')
  await user.click(drawer.getByRole('button', { name: 'Save' }))
  expect(
    await drawer.findByText(
      'Visitors must not see a group ID. Use a different name.'
    )
  ).toBeInTheDocument()
  expect(put).not.toHaveBeenCalled()

  await user.clear(name)
  await user.type(name, 'Official GPT')
  await user.click(drawer.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(2))
  expect(put).toHaveBeenLastCalledWith('/api/option/public-model-lines', {
    revision: 8,
    groups: {
      'gpt-main': {
        label: 'Official GPT',
        sort_order: 0,
        badges: [],
        representative_model: '',
        publish_health: false,
      },
    },
  })
})

it('rejects a duplicate ID and an impossible rate before sending', async () => {
  serve({ groups: groupsData() })
  const put = vi.spyOn(api, 'put').mockResolvedValue(saved)
  const { user } = renderSettings(<GroupsSettings rules={rules} />)
  await user.click(await screen.findByRole('button', { name: 'Add group' }))
  const drawer = within(await screen.findByRole('dialog'))
  await user.type(drawer.getByRole('textbox', { name: 'Group ID' }), 'default')
  const rate = drawer.getByRole('textbox', { name: 'Rate multiplier' })
  await user.clear(rate)
  await user.type(rate, '-1')
  await user.click(drawer.getByRole('button', { name: 'Save' }))
  expect(
    await drawer.findByText('A group with this ID already exists.')
  ).toBeInTheDocument()
  expect(
    drawer.getByText('Enter a number from 0 to 10000.')
  ).toBeInTheDocument()
  expect(put).not.toHaveBeenCalled()
})

it('does not throw away unsaved edits when the panel is closed', async () => {
  const { user, drawer } = await openGroup('^GPT main')
  await user.type(drawer.getByRole('textbox', { name: 'Display name' }), '!')
  await user.click(drawer.getByRole('button', { name: 'Cancel' }))
  const confirm = within(await screen.findByRole('alertdialog'))
  await user.click(confirm.getByRole('button', { name: 'Cancel' }))
  expect(drawer.getByRole('textbox', { name: 'Display name' })).toHaveValue(
    'GPT main!'
  )
})

it('keeps health private when only the public name changes', async () => {
  const server = {
    groups: groupsData({
      public_lines: {
        'gpt-main': {
          label: 'Listed',
          representative_model: 'model-test',
          publish_health: false,
        },
      },
    }),
  }
  const { user, drawer, put } = await openGroup('^GPT main', server)
  await user.type(drawer.getByRole('textbox', { name: 'Public name' }), ' 2')
  await user.click(drawer.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(2))
  expect(put).toHaveBeenLastCalledWith(
    '/api/option/public-model-lines',
    expect.objectContaining({
      groups: {
        'gpt-main': expect.objectContaining({
          representative_model: 'model-test',
          publish_health: false,
        }),
      },
    })
  )
})

it.each([true, false])(
  'can change health visibility from %s without editing the model',
  async (published) => {
    const { user, put, drawer } = await openGroup('^GPT main', {
      groups: groupsData({
        public_lines: {
          'gpt-main': {
            label: 'Listed',
            representative_model: 'model-test',
            publish_health: published,
          },
        },
      }),
    })
    const toggle = drawer.getByRole('switch', {
      name: 'Show health to visitors',
    })
    if (published) expect(toggle).toBeChecked()
    else expect(toggle).not.toBeChecked()
    await user.click(toggle)
    await user.click(drawer.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(put).toHaveBeenCalledTimes(2))
    expect(put).toHaveBeenLastCalledWith(
      '/api/option/public-model-lines',
      expect.objectContaining({
        groups: {
          'gpt-main': expect.objectContaining({
            representative_model: 'model-test',
            publish_health: !published,
          }),
        },
      })
    )
  }
)

it('requires a model and an explicit choice before displaying health to visitors', async () => {
  const { user, drawer, put } = await openGroup('^GPT main')
  await user.click(drawer.getByRole('switch', { name: 'Show to visitors' }))
  const toggle = drawer.getByRole('switch', { name: 'Show health to visitors' })
  expect(toggle).toHaveAttribute('aria-disabled', 'true')
  await user.click(toggle)
  expect(toggle).not.toBeChecked()
  await user.type(
    drawer.getByRole('textbox', { name: 'Public name' }),
    'Listed'
  )
  await user.type(
    drawer.getByRole('textbox', { name: 'Health measured on model' }),
    'model-test'
  )
  expect(toggle).not.toHaveAttribute('aria-disabled', 'true')
  expect(toggle).not.toBeChecked()
  await user.click(drawer.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(2))
  expect(put).toHaveBeenLastCalledWith(
    '/api/option/public-model-lines',
    expect.objectContaining({
      groups: {
        'gpt-main': expect.objectContaining({ publish_health: false }),
      },
    })
  )
})
