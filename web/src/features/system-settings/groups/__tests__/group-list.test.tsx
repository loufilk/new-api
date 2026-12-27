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

import { GroupList } from '../group-list'
import { conflict, groupsData, renderSettings, serve } from './fixtures'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

function renderList(data = groupsData()) {
  serve({ groups: data })
  return renderSettings(<GroupList data={data} reload={async () => data} />)
}

it('bulk editing sends only the rates that changed', async () => {
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true, data: { revision: 8 } } })
  const { user } = renderList()
  await user.click(screen.getByRole('button', { name: 'Edit rates' }))
  const rate = screen.getByRole('textbox', {
    name: 'Rate multiplier of GPT main',
  })
  await user.clear(rate)
  expect(rate).toBeInvalid()
  expect(screen.getByRole('button', { name: 'Save 1 rates' })).toBeDisabled()
  await user.type(rate, '0.4')
  const same = screen.getByRole('textbox', {
    name: 'Rate multiplier of default',
  })
  await user.clear(same)
  await user.type(same, '1')
  await user.click(screen.getByRole('button', { name: 'Save 1 rates' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledExactlyOnceWith('/api/option/groups/rates', {
      revision: 7,
      rates: { 'gpt-main': 0.4 },
    })
  )
})

it('shows what still uses a group instead of letting its deletion fail', async () => {
  const remove = vi
    .spyOn(api, 'delete')
    .mockResolvedValue({ data: { success: true, data: { revision: 8 } } })
  const { user } = renderList()
  await user.click(screen.getByRole('button', { name: 'Actions for GPT main' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
  let dialog = within(await screen.findByRole('alertdialog'))
  expect(dialog.getByText('12')).toBeInTheDocument()
  expect(dialog.getByRole('button', { name: 'Delete' })).toBeDisabled()
  await user.click(dialog.getByRole('button', { name: 'Cancel' }))
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())

  await user.click(
    screen.getByRole('button', { name: 'Actions for Private line' })
  )
  await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
  dialog = within(await screen.findByRole('alertdialog'))
  await user.click(dialog.getByRole('button', { name: 'Delete' }))
  await waitFor(() =>
    expect(remove).toHaveBeenCalledWith('/api/option/groups', {
      params: { name: 'private', revision: 7 },
    })
  )
})

it('the default group cannot be renamed or deleted', async () => {
  const { user } = renderList()
  await user.click(screen.getByRole('button', { name: 'Actions for default' }))
  expect(await screen.findByRole('menuitem', { name: 'Edit' })).toBeVisible()
  expect(screen.queryByRole('menuitem', { name: 'Delete' })).toBeNull()
  expect(screen.queryByRole('menuitem', { name: 'Change group ID' })).toBeNull()
})

it('retries an uncertain rename under the same request ID', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockRejectedValueOnce(new Error('connection lost'))
    .mockResolvedValue({
      data: {
        success: true,
        data: { renames: [], tokens: 12, users: 0, channels: 2 },
      },
    })
  const { user } = renderList()
  await user.click(screen.getByRole('button', { name: 'Actions for GPT main' }))
  await user.click(
    await screen.findByRole('menuitem', { name: 'Change group ID' })
  )
  const dialog = within(await screen.findByRole('alertdialog'))
  const id = dialog.getByRole('textbox', { name: 'Group ID' })
  await user.clear(id)
  await user.type(id, 'gpt-official')
  const submit = () =>
    user.click(dialog.getByRole('button', { name: 'Change group ID' }))
  await submit()
  await waitFor(() => expect(post).toHaveBeenCalledOnce())
  await waitFor(() =>
    expect(
      dialog.getByRole('button', { name: 'Change group ID' })
    ).toBeEnabled()
  )
  await submit()
  await waitFor(() => expect(post).toHaveBeenCalledTimes(2))
  const [first, second] = post.mock.calls.map(([, body]) => body)
  expect(first).toEqual({
    renames: [{ from: 'gpt-main', to: 'gpt-official' }],
    options: {},
    expected: {},
    request_id: expect.any(String),
  })
  expect(second).toEqual(first)
})

it('still lists groups when the server could not count their usage', () => {
  renderList(groupsData({ usage: null }))
  const row = within(screen.getByRole('table', { name: 'Groups' }))
    .getByRole('button', { name: /^GPT main/ })
    .closest('tr') as HTMLElement
  expect(within(row).getAllByText('-').length).toBeGreaterThan(0)
  expect(within(row).queryByText('None enabled')).toBeNull()
})

it('bulk edits retain their starting revision until a conflict is resolved', async () => {
  const put = vi
    .spyOn(api, 'put')
    .mockRejectedValueOnce(conflict)
    .mockResolvedValue({ data: { success: true, data: { revision: 9 } } })
  const { user, rerender } = renderList()
  await user.click(screen.getByRole('button', { name: 'Edit rates' }))
  const rate = screen.getByRole('textbox', {
    name: 'Rate multiplier of GPT main',
  })
  await user.clear(rate)
  await user.type(rate, '0.4')
  const updated = groupsData({ revision: 8 })
  updated.groups[1].ratio = 0.9
  rerender(<GroupList data={updated} reload={async () => updated} />)
  await user.click(screen.getByRole('button', { name: /Save .*rates/ }))
  await waitFor(() => expect(put).toHaveBeenCalled())
  expect(put.mock.calls[0][1]).toMatchObject({ revision: 7 })
  const prompt = within(await screen.findByRole('alertdialog'))
  expect(prompt.getByText(/0\.9×.*0\.4×/)).toBeVisible()
  await user.click(prompt.getByRole('button', { name: 'Keep my edits' }))
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  expect(put).toHaveBeenCalledTimes(1)
  await user.click(screen.getByRole('button', { name: 'Save 1 rates' }))
  await waitFor(() =>
    expect(put).toHaveBeenLastCalledWith('/api/option/groups/rates', {
      revision: 8,
      rates: { 'gpt-main': 0.4 },
    })
  )
})

it('accepting the current price keeps unrelated bulk edits', async () => {
  const put = vi
    .spyOn(api, 'put')
    .mockRejectedValueOnce(conflict)
    .mockResolvedValue({
      data: { success: true, data: { revision: 9 } },
    })
  const { user, rerender } = renderList()
  await user.click(screen.getByRole('button', { name: 'Edit rates' }))
  for (const [label, value] of [
    ['GPT main', '0.4'],
    ['default', '0.7'],
  ]) {
    const input = screen.getByRole('textbox', {
      name: `Rate multiplier of ${label}`,
    })
    await user.clear(input)
    await user.type(input, value)
  }
  const latest = groupsData({ revision: 8 })
  latest.groups[1].ratio = 0.9
  rerender(<GroupList data={latest} reload={async () => latest} />)
  await user.click(screen.getByRole('button', { name: 'Save 2 rates' }))
  const prompt = within(await screen.findByRole('alertdialog'))
  await user.click(prompt.getByRole('button', { name: 'Use latest rates' }))
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  expect(
    screen.getByRole('textbox', { name: 'Rate multiplier of GPT main' })
  ).toHaveValue('0.9')
  await user.click(screen.getByRole('button', { name: 'Save 1 rates' }))
  await waitFor(() =>
    expect(put).toHaveBeenLastCalledWith('/api/option/groups/rates', {
      revision: 8,
      rates: { default: 0.7 },
    })
  )
})

it('lists groups without a working channel first', () => {
  const data = groupsData()
  const last = data.groups.at(-1)?.name ?? ''
  for (const name of Object.keys(data.usage ?? {})) {
    const usage = data.usage?.[name]
    if (usage) usage.enabled_channels = name === last ? 0 : 1
  }
  renderList(data)
  const first = within(screen.getByRole('table')).getAllByRole('row')[1]
  expect(within(first).getByText(last)).toBeInTheDocument()
})

it('offers a customer notice only when the server can store it', async () => {
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true, data: {} } })
  const { user } = renderList()
  await user.click(screen.getByRole('button', { name: 'Actions for GPT main' }))
  expect(await screen.findByRole('menuitem', { name: 'Edit' })).toBeVisible()
  expect(
    screen.queryByRole('menuitem', { name: 'Notice for customers' })
  ).toBeNull()
  cleanup()

  const next = renderList({ ...groupsData(), notices: {} })
  await next.user.click(
    screen.getByRole('button', { name: 'Actions for GPT main' })
  )
  await next.user.click(
    await screen.findByRole('menuitem', { name: 'Notice for customers' })
  )
  await next.user.type(
    await screen.findByRole('textbox', { name: 'What customers read' }),
    'Maintenance'
  )
  await next.user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledExactlyOnceWith('/api/option/groups/notice', {
      group: 'gpt-main',
      level: 'degraded',
      message: 'Maintenance',
    })
  )
})
