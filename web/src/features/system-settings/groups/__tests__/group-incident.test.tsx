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
import {
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import type { Announcement } from '../../content/announcements'
import type { GroupsData } from '../api'
import { GroupList } from '../group-list'
import { group, groupsData, renderSettings, serve } from './fixtures'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

const usage = {
  users: 0,
  keys: 0,
  channels: 1,
  enabled_channels: 1,
  grants: 0,
  personal_rates: 0,
}

function siteData(patch: Partial<GroupsData> = {}): GroupsData {
  return groupsData({
    groups: [
      group('gpt-main', { label: 'GPT main', platform: 'openai' }),
      group('gpt-empty', { label: 'GPT empty', platform: 'openai' }),
      group('claude', { label: 'Claude', platform: 'anthropic' }),
      group('gpt-spare', { label: 'GPT spare', platform: 'openai' }),
      group('private', { label: 'Private line', access: 'granted' }),
    ],
    usage: {
      'gpt-main': usage,
      'gpt-empty': { ...usage, enabled_channels: 0 },
      claude: usage,
      'gpt-spare': usage,
      private: usage,
    },
    notices: {},
    ...patch,
  })
}

const problem = {
  level: 'down' as const,
  message: 'GPT main is not working right now. We are fixing it.',
}

const reported: Announcement = {
  id: 4,
  content: 'GPT main is not working right now.',
  publishDate: '2026-12-27T08:00:00.000Z',
  type: 'error',
  group: 'gpt-main',
}

const unrelated: Announcement = {
  id: 9,
  content: 'Happy new year',
  publishDate: '2026-12-26T08:00:00.000Z',
  type: 'default',
}

function renderGroups(data: GroupsData, announcements: Announcement[] = []) {
  const server = {
    groups: data,
    options: [
      {
        key: 'console_setting.announcements',
        value: JSON.stringify(announcements),
      },
    ],
  }
  serve(server)
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true, data: {} } })
  const view = renderSettings(
    <GroupList data={data} reload={async () => data} />
  )
  return { ...view, put, server }
}

/** The announcements the last request stored. */
function published(put: ReturnType<typeof renderGroups>['put']) {
  const body = put.mock.calls.find(([url]) => url === '/api/option/')?.[1]
  const option = body as { key: string; value: string } | undefined
  expect(option?.key).toBe('console_setting.announcements')
  return JSON.parse(option?.value ?? '[]') as Announcement[]
}

async function openReport(user: ReturnType<typeof renderSettings>['user']) {
  await user.click(screen.getByRole('button', { name: 'Report a problem' }))
  const dialog = within(await screen.findByRole('dialog'))
  await user.selectOptions(
    dialog.getByRole('combobox', { name: 'Group' }),
    'GPT main'
  )
  return dialog
}

it('one window stores the notice, the replacement and the announcement', async () => {
  const { user, put } = renderGroups(siteData(), [unrelated])
  const dialog = await openReport(user)

  // Filled in already: the same platform, open to everyone and working.
  expect(
    dialog.getByRole('combobox', { name: 'Suggest another group' })
  ).toHaveDisplayValue('GPT spare')
  expect(
    dialog.getByRole('textbox', { name: 'What customers read' })
  ).toHaveValue('GPT main is not working right now. We are fixing it.')
  await user.click(dialog.getByRole('button', { name: 'Unstable' }))
  const message =
    'GPT main is unstable right now. Some requests may fail or be slow. We are fixing it.'
  expect(
    dialog.getByRole('textbox', { name: 'What customers read' })
  ).toHaveValue(message)
  await user.click(dialog.getByRole('button', { name: 'Save and publish' }))

  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(put).toHaveBeenNthCalledWith(
    1,
    '/api/option/groups/notice',
    expect.objectContaining({
      group: 'gpt-main',
      level: 'degraded',
      message,
      suggest_group: 'gpt-spare',
    })
  )
  expect(published(put)).toEqual([
    unrelated,
    {
      id: 10,
      group: 'gpt-main',
      type: 'warning',
      content: `${message} Please use GPT spare in the meantime.`,
      publishDate: expect.any(String),
    },
  ])
})

it('keeps a text that was edited when the status changes', async () => {
  const { user } = renderGroups(siteData())
  const dialog = await openReport(user)
  const message = dialog.getByRole('textbox', { name: 'What customers read' })
  await user.clear(message)
  await user.type(message, 'Back at 6 pm.')

  await user.click(dialog.getByRole('button', { name: 'Unstable' }))

  expect(message).toHaveValue('Back at 6 pm.')
  expect(
    dialog.getByRole('textbox', { name: 'Announcement text' })
  ).toHaveValue('Back at 6 pm. Please use GPT spare in the meantime.')
})

it('never announces a group that is not open to everyone', async () => {
  const { user, put } = renderGroups(siteData())
  await user.click(screen.getByRole('button', { name: 'Report a problem' }))
  const dialog = within(await screen.findByRole('dialog'))
  await user.selectOptions(
    dialog.getByRole('combobox', { name: 'Group' }),
    'Private line'
  )

  const announce = dialog.getByRole('switch', {
    name: 'Also publish an announcement',
  })
  expect(announce).toHaveAttribute('aria-disabled', 'true')
  expect(announce).not.toBeChecked()
  await user.click(dialog.getByRole('button', { name: 'Save' }))

  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(put.mock.calls.map(([url]) => url)).toEqual([
    '/api/option/groups/notice',
  ])
})

it('does not name a group customers cannot choose in the announcement', async () => {
  const { user } = renderGroups(siteData())
  const dialog = await openReport(user)

  await user.selectOptions(
    dialog.getByRole('combobox', { name: 'Suggest another group' }),
    'Private line'
  )

  expect(
    dialog.getByRole('textbox', { name: 'Announcement text' })
  ).toHaveValue('GPT main is not working right now. We are fixing it.')
})

it('a second attempt after a failed announcement does not repeat the notice', async () => {
  const { user, put } = renderGroups(siteData())
  let failures = 1
  put.mockImplementation(async (url) => {
    if (url === '/api/option/' && failures-- > 0) throw new Error('offline')
    return { data: { success: true, data: {} } }
  })
  const dialog = await openReport(user)

  await user.click(dialog.getByRole('button', { name: 'Save and publish' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(2))
  const again = dialog.getByRole('button', { name: 'Save and publish' })
  await waitFor(() => expect(again).toBeEnabled())
  await user.click(again)

  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(put.mock.calls.map(([url]) => url)).toEqual([
    '/api/option/groups/notice',
    '/api/option/',
    '/api/option/',
  ])
})

it('recovery removes the notice and answers the announcement that reported it', async () => {
  const { user, put, server } = renderGroups(
    siteData({ notices: { 'gpt-main': problem } }),
    [reported]
  )
  await user.click(
    screen.getByRole('button', { name: 'GPT main is back to normal' })
  )
  const dialog = within(await screen.findByRole('dialog'))
  expect(
    dialog.getByRole('switch', { name: 'Also update the announcement' })
  ).toBeChecked()
  // Published by someone else while the window was open.
  server.options = [
    {
      key: 'console_setting.announcements',
      value: JSON.stringify([reported, unrelated]),
    },
  ]
  await user.click(dialog.getByRole('button', { name: 'Back to normal' }))

  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(put).toHaveBeenNthCalledWith(1, '/api/option/groups/notice', {
    group: 'gpt-main',
    level: 'info',
    message: '',
  })
  // Every visitor receives this list, so the group ID leaves it with the
  // problem: the group may be restricted later.
  expect(published(put)).toEqual([
    {
      id: 4,
      type: 'success',
      content:
        'GPT main is working normally again.\n\nEarlier announcement: GPT main is not working right now.',
      publishDate: expect.any(String),
    },
    unrelated,
  ])
})

it('recovery only announces when the problem was announced', async () => {
  const { user, put } = renderGroups(
    siteData({ notices: { 'gpt-main': problem } }),
    [unrelated]
  )
  await user.click(
    screen.getByRole('button', { name: 'GPT main is back to normal' })
  )
  const dialog = within(await screen.findByRole('dialog'))
  expect(
    dialog.getByRole('switch', { name: 'Also publish an announcement' })
  ).not.toBeChecked()

  await user.click(dialog.getByRole('button', { name: 'Back to normal' }))

  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(put).toHaveBeenCalledOnce()
})

it('joins Chinese sentences without a space', async () => {
  const { user } = renderGroups(siteData())
  const dialog = await openReport(user)
  const message = dialog.getByRole('textbox', { name: 'What customers read' })
  await user.clear(message)
  await user.type(message, '我们正在修复。')

  expect(
    dialog.getByRole('textbox', { name: 'Announcement text' })
  ).toHaveValue('我们正在修复。Please use GPT spare in the meantime.')
})

it('does not carry private text or an obsolete suggestion across group selections', async () => {
  const { user, put } = renderGroups(siteData())
  const dialog = await openReport(user)
  const picker = dialog.getByRole('combobox', { name: 'Group' })
  const alt = dialog.getByRole('combobox', { name: 'Suggest another group' })
  await user.selectOptions(alt, 'Private line')
  await user.selectOptions(picker, 'Private line')
  const msg = dialog.getByRole('textbox', { name: 'What customers read' })
  await user.clear(msg)
  await user.type(msg, 'Only for members of Private line')
  await user.selectOptions(picker, 'GPT spare')
  expect(msg).toHaveValue(
    'GPT spare is not working right now. We are fixing it.'
  )
  expect(alt).toHaveDisplayValue('GPT main')
  expect(
    dialog.getByRole('textbox', { name: 'Announcement text' })
  ).toHaveValue(
    'GPT spare is not working right now. We are fixing it. Please use GPT main in the meantime.'
  )
  await user.click(dialog.getByRole('button', { name: 'Save and publish' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(2))
  expect(JSON.stringify(put.mock.calls)).not.toContain('Private line')
})

it('saves the announcement with the notice in one operation on capable servers', async () => {
  const { user, put } = renderGroups(
    siteData({ revision: 11, notice_announcement: true })
  )
  const dialog = await openReport(user)
  await user.click(dialog.getByRole('button', { name: 'Save and publish' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(put).toHaveBeenCalledTimes(1)
  expect(put).toHaveBeenCalledWith(
    '/api/option/groups/notice',
    expect.objectContaining({
      group: 'gpt-main',
      level: 'down',
      revision: 11,
      suggest_group: 'gpt-spare',
      announcement:
        'GPT main is not working right now. We are fixing it. Please use GPT spare in the meantime.',
    })
  )
})
it('recovers a group with one write, without falling back to two writes on a conflict', async () => {
  const { user, put } = renderGroups(
    siteData({
      revision: 5,
      notice_announcement: true,
      notices: { 'gpt-main': problem },
    }),
    [reported]
  )
  put.mockRejectedValueOnce({
    response: {
      status: 409,
      data: { success: false, message: 'Settings changed' },
    },
  })
  await user.click(
    screen.getByRole('button', { name: 'GPT main is back to normal' })
  )
  const dialog = within(await screen.findByRole('dialog'))
  await user.click(dialog.getByRole('button', { name: 'Back to normal' }))
  await waitFor(() =>
    expect(dialog.getByRole('button', { name: 'Back to normal' })).toBeEnabled()
  )
  expect(put).toHaveBeenCalledTimes(1)
  expect(put).toHaveBeenCalledWith(
    '/api/option/groups/notice',
    expect.objectContaining({
      group: 'gpt-main',
      revision: 5,
      message: '',
      announcement: expect.stringContaining('working normally'),
    })
  )
  await user.click(dialog.getByRole('button', { name: 'Back to normal' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(put).toHaveBeenCalledTimes(2)
})
it('prevents a 101st announcement before saving a legacy notice and still allows notice only', async () => {
  const full = Array.from({ length: 100 }, (_, id) => ({
    ...unrelated,
    id: id + 1,
  }))
  const { user, put } = renderGroups(siteData(), full)
  const dialog = await openReport(user)
  expect(
    await dialog.findByText('Announcements cannot exceed 100 entries')
  ).toBeVisible()
  expect(
    dialog.getByRole('button', { name: 'Save and publish' })
  ).toBeDisabled()
  expect(put).not.toHaveBeenCalled()
  await user.click(
    dialog.getByRole('switch', { name: 'Also publish an announcement' })
  )
  await user.click(dialog.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
})

it('does not publish a problem that would already have expired', async () => {
  const { user, put } = renderGroups(siteData({ notice_announcement: true }))
  const dialog = await openReport(user)
  const end = dialog.getByLabelText('Remove automatically at (optional)')
  const save = dialog.getByRole('button', { name: 'Save and publish' })
  fireEvent.change(end, { target: { value: '2001-01-01T09:30' } })
  await user.click(save)
  expect(put).not.toHaveBeenCalled()
  expect(end).toHaveAccessibleDescription(
    'Expiration time cannot be earlier than current time'
  )
  fireEvent.change(end, { target: { value: '2090-03-04T10:20' } })
  expect(end).not.toHaveAccessibleDescription()
  await user.click(save)
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/option/groups/notice',
      expect.objectContaining({
        ends_at: new Date('2090-03-04T10:20').getTime() / 1000,
      })
    )
  )
})
