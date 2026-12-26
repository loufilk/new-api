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
import { groupsData, renderSettings, serve } from './fixtures'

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
