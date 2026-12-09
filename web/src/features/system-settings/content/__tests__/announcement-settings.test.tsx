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
import { Toaster } from 'sonner'
import { expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { AnnouncementsSection } from '../announcements-section'
import { ApiInfoSection } from '../api-info-section'
import { FAQSection } from '../faq-section'
import { UptimeKumaSection } from '../uptime-kuma-section'

function renderSettings(data = '[]') {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const request = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const view = (value: string) => (
    <QueryClientProvider client={client}>
      <AnnouncementsSection enabled data={value} />
      <Toaster />
    </QueryClientProvider>
  )
  const rendered = render(view(data))
  return {
    client,
    request,
    user: userEvent.setup(),
    refresh: (value: string) => rendered.rerender(view(value)),
  }
}

test('administrator adds a long multi-image announcement, previews it and explicitly saves the original Markdown', async () => {
  const { request, user } = renderSettings()
  await user.click(screen.getByRole('button', { name: 'Add Announcement' }))
  const dialog = screen.getByRole('dialog', { name: 'Add Announcement' })
  const source = `Maintenance schedule\n\n![First](https://images.example.test/a.png?key=${'x'.repeat(600)})\n\n![Second](https://images.example.test/b.png)\n\nText remains.`
  fireEvent.change(within(dialog).getByRole('textbox', { name: 'Content' }), {
    target: { value: source },
  })
  await user.click(within(dialog).getByRole('button', { name: 'Preview' }))
  expect(
    await within(dialog).findByRole('img', { name: 'First' })
  ).toHaveAttribute('referrerpolicy', 'no-referrer')
  expect(within(dialog).getByRole('img', { name: 'Second' })).toBeVisible()
  expect(request).not.toHaveBeenCalled()
  await user.click(within(dialog).getByRole('button', { name: 'Add' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  await user.click(screen.getByRole('button', { name: 'Save Settings' }))
  await waitFor(() =>
    expect(request).toHaveBeenCalledWith('/api/option/', {
      key: 'console_setting.announcements',
      value: expect.any(String),
    })
  )
  const payload = request.mock.calls[0][1] as { value: string }
  expect(JSON.parse(payload.value)[0].content).toBe(source)
})

test('content over 10000 UTF-16 units remains editable and cannot be added', async () => {
  const { request, user } = renderSettings()
  await user.click(screen.getByRole('button', { name: 'Add Announcement' }))
  const dialog = screen.getByRole('dialog', { name: 'Add Announcement' })
  fireEvent.change(within(dialog).getByRole('textbox', { name: 'Content' }), {
    target: { value: `${'😀'.repeat(5000)}x` },
  })
  await user.click(within(dialog).getByRole('button', { name: 'Add' }))
  expect(
    await within(dialog).findByText('Content cannot exceed 10000 characters')
  ).toBeVisible()
  expect(request).not.toHaveBeenCalled()
  expect(within(dialog).getByRole('textbox', { name: 'Content' })).toHaveValue(
    `${'😀'.repeat(5000)}x`
  )
})

test('legacy oversized collections can be read but saving more than 256 KiB is rejected without truncation', async () => {
  const rows = Array.from({ length: 10 }, (_, index) => ({
    id: index + 1,
    content: '中'.repeat(9999),
    publishDate: '2026-11-01T00:00:00Z',
    type: 'default',
  }))
  const { request, user } = renderSettings(JSON.stringify(rows))
  await user.click(screen.getByRole('button', { name: 'Add Announcement' }))
  const dialog = screen.getByRole('dialog', { name: 'Add Announcement' })
  fireEvent.change(within(dialog).getByRole('textbox', { name: 'Content' }), {
    target: { value: 'Additional entry' },
  })
  await user.click(within(dialog).getByRole('button', { name: 'Add' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  await user.click(screen.getByRole('button', { name: 'Save Settings' }))
  expect(
    await screen.findByText('Announcements cannot exceed 256 KiB in total')
  ).toBeVisible()
  expect(request).not.toHaveBeenCalled()
  expect(screen.getByText('Additional entry')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Save Settings' })).toBeEnabled()
})

test('cancelled image drafts do not modify saved announcements', async () => {
  const { request, user } = renderSettings()
  await user.click(screen.getByRole('button', { name: 'Add Announcement' }))
  const dialog = screen.getByRole('dialog', { name: 'Add Announcement' })
  fireEvent.change(within(dialog).getByRole('textbox', { name: 'Content' }), {
    target: { value: '![Draft](https://images.example.test/draft.png)' },
  })
  await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(screen.getByRole('button', { name: 'Save Settings' })).toBeDisabled()
  expect(request).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: 'Add Announcement' }))
  expect(screen.getByRole('textbox', { name: 'Content' })).toHaveValue('')
})

test('an unfinished optional image URL does not block saving valid announcement text', async () => {
  const { request, user } = renderSettings()
  await user.click(screen.getByRole('button', { name: 'Add Announcement' }))
  const dialog = screen.getByRole('dialog', { name: 'Add Announcement' })
  fireEvent.change(within(dialog).getByRole('textbox', { name: 'Content' }), {
    target: { value: 'Keep this text' },
  })
  fireEvent.change(within(dialog).getByLabelText('Image URL'), {
    target: { value: 'unfinished-url' },
  })
  await user.click(within(dialog).getByRole('button', { name: 'Add' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  await user.click(screen.getByRole('button', { name: 'Save Settings' }))
  await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
  const payload = request.mock.calls[0][1] as { value: string }
  expect(JSON.parse(payload.value)[0].content).toBe('Keep this text')
})

test('deleting a selected announcement does not select a new row that reuses its ID', async () => {
  const { request, user } = renderSettings(
    JSON.stringify([
      {
        id: 1,
        content: 'First',
        publishDate: '2026-11-01T00:00:00Z',
        type: 'default',
      },
      {
        id: 2,
        content: 'Remove me',
        publishDate: '2026-11-02T00:00:00Z',
        type: 'default',
      },
    ])
  )
  const row = screen.getByRole('row', { name: /Remove me/ })
  await user.click(within(row).getByRole('checkbox'))
  await user.click(within(row).getByRole('button', { name: 'Open menu' }))
  await user.click(screen.getByRole('menuitem', { name: /Delete/ }))
  const confirm = await screen.findByRole('alertdialog')
  await user.click(within(confirm).getByRole('button', { name: 'Delete' }))
  await user.click(screen.getByRole('button', { name: 'Add Announcement' }))
  const form = await screen.findByRole('dialog', { name: 'Add Announcement' })
  fireEvent.change(within(form).getByRole('textbox', { name: 'Content' }), {
    target: { value: 'New entry' },
  })
  await user.click(within(form).getByRole('button', { name: 'Add' }))
  const added = await screen.findByRole('row', { name: /New entry/ })
  expect(within(added).getByRole('checkbox')).not.toBeChecked()
  expect(screen.getByRole('button', { name: /Delete.*0/ })).toBeDisabled()
  expect(request).not.toHaveBeenCalled()
})

test('refreshing an announcement closes an edit for the previous row with the same ID', async () => {
  const data = (content: string) =>
    JSON.stringify([
      { id: 1, content, type: 'default', publishDate: '2026-11-01T00:00:00Z' },
    ])
  const { user, refresh, request } = renderSettings(
    data('Original announcement')
  )
  const row = screen.getByRole('row', { name: /Original announcement/ })
  await user.click(within(row).getByRole('button', { name: 'Edit' }))
  const dialog = await screen.findByRole('dialog')
  fireEvent.change(within(dialog).getByRole('textbox', { name: 'Content' }), {
    target: { value: 'Unsaved edit' },
  })
  refresh(data('Replacement announcement'))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(
    screen.getByRole('row', { name: /Replacement announcement/ })
  ).toBeVisible()
  expect(screen.getByRole('button', { name: 'Save Settings' })).toBeDisabled()
  expect(request).not.toHaveBeenCalled()
})

test('a refreshed row cannot be removed by an earlier confirmation', async () => {
  const data = (content: string) =>
    JSON.stringify([
      { id: 1, content, publishDate: '2026-11-01T00:00:00Z', type: 'default' },
    ])
  const { user, refresh, request } = renderSettings(data('Old announcement'))
  const row = screen.getByRole('row', { name: /Old announcement/ })
  await user.click(within(row).getByRole('button', { name: 'Open menu' }))
  await user.click(await screen.findByRole('menuitem', { name: /Delete/ }))
  expect(await screen.findByRole('alertdialog')).toBeVisible()
  refresh(data('Replacement announcement'))
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  expect(
    screen.getByRole('row', { name: /Replacement announcement/ })
  ).toBeVisible()
  expect(screen.getByRole('button', { name: 'Save Settings' })).toBeDisabled()
  expect(request).not.toHaveBeenCalled()
})

test('cancelling batch deletion leaves the selected announcements editable', async () => {
  const entries = ['keep', 'remove A', 'remove B'].map((content, i) => ({
    id: i + 1,
    content,
    publishDate: '2026-11-01T00:00:00Z',
    type: 'default',
  }))
  const { user, request } = renderSettings(JSON.stringify(entries))
  for (const name of ['remove A', 'remove B']) {
    await user.click(
      within(screen.getByRole('row', { name: new RegExp(name) })).getByRole(
        'checkbox'
      )
    )
  }
  const bulk = screen.getByRole('button', { name: /Delete.*2/ })
  await user.click(bulk)
  await user.click(
    within(await screen.findByRole('alertdialog')).getByRole('button', {
      name: 'Cancel',
    })
  )
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  expect(bulk).toBeEnabled()
  await user.click(bulk)
  await user.click(
    within(await screen.findByRole('alertdialog')).getByRole('button', {
      name: 'Delete',
    })
  )
  await waitFor(() =>
    expect(screen.queryByRole('row', { name: /remove A/ })).toBeNull()
  )
  expect(screen.queryByRole('row', { name: /remove B/ })).toBeNull()
  expect(screen.getByRole('row', { name: /keep/ })).toBeVisible()
  expect(request).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: 'Save Settings' }))
  await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
  expect(
    JSON.parse((request.mock.calls[0][1] as { value: string }).value)
  ).toEqual([entries[0]])
})

test('API addresses show later server-side visibility changes after a local toggle', async () => {
  const client = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  })
  const request = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const view = (enabled: boolean) => (
    <QueryClientProvider client={client}>
      <ApiInfoSection enabled={enabled} data='[]' />
    </QueryClientProvider>
  )
  const rendered = render(view(true))
  const toggle = screen.getByRole('switch')
  await userEvent.setup().click(toggle)
  await waitFor(() => expect(toggle).not.toBeChecked())
  expect(request).toHaveBeenCalledWith('/api/option/', {
    key: 'console_setting.api_info_enabled',
    value: false,
  })
  rendered.rerender(view(false))
  rendered.rerender(view(true))
  expect(toggle).toBeChecked()
})

test.each([
  {
    name: 'FAQ',
    Component: FAQSection,
    key: 'console_setting.faq',
    row: { question: 'Q', answer: 'A' },
  },
  {
    name: 'API',
    Component: ApiInfoSection,
    key: 'console_setting.api_info',
    row: {
      url: 'https://example.test',
      description: 'fixture',
      route: '/v1',
      color: 'blue',
    },
  },
  {
    name: 'Uptime Kuma',
    Component: UptimeKumaSection,
    key: 'console_setting.uptime_kuma_groups',
    row: { categoryName: 'fixture', slug: 'test', url: 'https://example.test' },
  },
])(
  '$name saves the same selected-row deletion to its own option',
  async ({ Component, key, row }) => {
    const client = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    })
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const data = JSON.stringify([
      { id: 15, ...row },
      { id: 23, ...row },
    ])
    render(
      <QueryClientProvider client={client}>
        <Component enabled data={data} />
      </QueryClientProvider>
    )
    const user = userEvent.setup()
    const [, first] = screen.getAllByRole('row')
    await user.click(within(first).getByRole('checkbox'))
    await user.click(screen.getByRole('button', { name: /Delete.*1/ }))
    await user.click(
      within(await screen.findByRole('alertdialog')).getByRole('button', {
        name: 'Delete',
      })
    )
    await waitFor(() => expect(screen.getAllByRole('row')).toHaveLength(2))
    expect(request).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Save Settings' }))
    await waitFor(() =>
      expect(request).toHaveBeenCalledWith('/api/option/', {
        key,
        value: JSON.stringify([{ id: 23, ...row }]),
      })
    )
  }
)
