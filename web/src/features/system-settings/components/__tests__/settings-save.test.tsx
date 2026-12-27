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
import { zodResolver } from '@hookform/resolvers/zod'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createPortal } from 'react-dom'
import { useForm } from 'react-hook-form'
import { afterEach, expect, it, vi } from 'vitest'
import { z } from 'zod'

import {
  saveBar,
  SettingsPageFixture,
} from '../../__tests__/settings-page-fixture'
import { SettingsSaveEntry, SettingsSaveForm } from '../settings-save'

afterEach(cleanup)

const schema = z.object({ name: z.string().min(1), secret: z.string() })

type Values = z.infer<typeof schema>

function TestForm(props: {
  label: string
  onSubmit: (values: Values) => unknown
}) {
  const form = useForm<Values>({
    resolver: zodResolver(schema),
    defaultValues: { name: 'old', secret: '' },
  })
  return (
    <SettingsSaveForm
      form={form}
      onSubmit={props.onSubmit}
      aria-label={props.label}
    >
      <input aria-label={`${props.label} name`} {...form.register('name')} />
      <input
        aria-label={`${props.label} secret`}
        {...form.register('secret')}
      />
    </SettingsSaveForm>
  )
}

async function renderPage(page: React.ReactNode) {
  const root = createRootRoute({ component: Outlet })
  const router = createRouter({
    routeTree: root.addChildren([
      createRoute({
        getParentRoute: () => root,
        path: '/',
        component: () => <SettingsPageFixture>{page}</SettingsPageFixture>,
      }),
      createRoute({
        getParentRoute: () => root,
        path: '/other',
        component: () => <p>Other page</p>,
      }),
    ]),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  render(
    <QueryClientProvider client={new QueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return { router, user: userEvent.setup() }
}

async function retype(
  user: ReturnType<typeof userEvent.setup>,
  name: string,
  value: string
) {
  const input = screen.getByRole('textbox', { name })
  await user.clear(input)
  await user.type(input, value)
}

it('shows one bar that counts and saves the changes of every form', async () => {
  const first = vi.fn()
  const second = vi.fn()
  const { user } = await renderPage(
    <>
      <TestForm label='First' onSubmit={first} />
      <TestForm label='Second' onSubmit={second} />
    </>
  )
  expect(saveBar()).not.toBeInTheDocument()

  await retype(user, 'First name', 'new')
  expect(saveBar()).toHaveTextContent('Unsaved changes: 1')
  await retype(user, 'First secret', 'token')
  await retype(user, 'Second name', 'also new')
  expect(saveBar()).toHaveTextContent('Unsaved changes: 3')
  expect(first).not.toHaveBeenCalled()

  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(saveBar()).not.toBeInTheDocument())
  expect(first).toHaveBeenCalledExactlyOnceWith({
    name: 'new',
    secret: 'token',
  })
  expect(second).toHaveBeenCalledExactlyOnceWith({
    name: 'also new',
    secret: '',
  })
})

it('keeps the changes that could not be saved and saves the others', async () => {
  const failing = vi.fn().mockRejectedValue(new Error('offline'))
  const working = vi.fn()
  const { user } = await renderPage(
    <>
      <TestForm label='Failing' onSubmit={failing} />
      <TestForm label='Working' onSubmit={working} />
    </>
  )
  await retype(user, 'Failing name', 'draft')
  await retype(user, 'Working name', 'new')

  await user.click(screen.getByRole('button', { name: 'Save' }))

  await waitFor(() => expect(saveBar()).toHaveTextContent('Unsaved changes: 1'))
  expect(working).toHaveBeenCalledOnce()
  expect(screen.getByRole('textbox', { name: 'Failing name' })).toHaveValue(
    'draft'
  )

  failing.mockResolvedValue(undefined)
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(saveBar()).not.toBeInTheDocument())
  expect(failing).toHaveBeenCalledTimes(2)
  expect(working).toHaveBeenCalledOnce()
})

it('does not send a value the form rejects', async () => {
  const onSubmit = vi.fn()
  const { user } = await renderPage(
    <TestForm label='First' onSubmit={onSubmit} />
  )
  await user.clear(screen.getByRole('textbox', { name: 'First name' }))

  await user.click(screen.getByRole('button', { name: 'Save' }))

  await waitFor(() =>
    expect(screen.getByRole('textbox', { name: 'First name' })).toHaveFocus()
  )
  expect(onSubmit).not.toHaveBeenCalled()
  expect(saveBar()).toBeVisible()
})

it('Undo restores every form and hides the bar', async () => {
  const onSubmit = vi.fn()
  const { user } = await renderPage(
    <>
      <TestForm label='First' onSubmit={onSubmit} />
      <TestForm label='Second' onSubmit={onSubmit} />
    </>
  )
  await retype(user, 'First name', 'draft')
  await retype(user, 'Second secret', 'draft')

  await user.click(screen.getByRole('button', { name: 'Undo' }))

  expect(saveBar()).not.toBeInTheDocument()
  expect(screen.getByRole('textbox', { name: 'First name' })).toHaveValue('old')
  expect(screen.getByRole('textbox', { name: 'Second secret' })).toHaveValue('')
  expect(onSubmit).not.toHaveBeenCalled()
})

it('pressing Enter saves the form, but not from a dialog opened in it', async () => {
  const savePage = vi.fn()
  const saveDialog = vi.fn((event: React.FormEvent) => event.preventDefault())
  function PageWithDialog() {
    const form = useForm({ defaultValues: { name: 'old' } })
    return (
      <SettingsSaveForm form={form} onSubmit={savePage}>
        <input aria-label='Page name' {...form.register('name')} />
        {createPortal(
          <form onSubmit={saveDialog}>
            <input aria-label='Rule name' />
          </form>,
          document.body
        )}
      </SettingsSaveForm>
    )
  }
  const { user } = await renderPage(<PageWithDialog />)
  await retype(user, 'Page name', 'new')

  await user.type(
    screen.getByRole('textbox', { name: 'Rule name' }),
    'a{Enter}'
  )
  expect(saveDialog).toHaveBeenCalledOnce()
  expect(savePage).not.toHaveBeenCalled()
  expect(saveBar()).toHaveTextContent('Unsaved changes: 1')

  await user.type(screen.getByRole('textbox', { name: 'Page name' }), '{Enter}')
  await waitFor(() => expect(savePage).toHaveBeenCalledOnce())
})

it('blocks saving while the only changes are not valid yet', async () => {
  const onSave = vi.fn()
  await renderPage(
    <SettingsSaveEntry
      changes={2}
      isSaveDisabled
      onSave={onSave}
      onDiscard={vi.fn()}
    />
  )
  expect(saveBar()).toHaveTextContent('Unsaved changes: 2')
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Undo' })).toBeEnabled()
})

it('asks before leaving with unsaved changes', async () => {
  const { router, user } = await renderPage(
    <TestForm label='First' onSubmit={vi.fn()} />
  )
  await retype(user, 'First name', 'draft')

  router.history.push('/other')
  const dialog = await screen.findByRole('alertdialog')
  await user.click(within(dialog).getByRole('button', { name: 'Stay' }))
  await waitFor(() =>
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  )
  expect(screen.getByRole('textbox', { name: 'First name' })).toHaveValue(
    'draft'
  )

  await user.click(screen.getByRole('button', { name: 'Undo' }))
  router.history.push('/other')
  expect(await screen.findByText('Other page')).toBeVisible()
  expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
})

it('asks before leaving while a write is pending and preserves a failed edit', async () => {
  let finish!: (value: false) => void
  const onSubmit = vi.fn(
    () =>
      new Promise<false>((resolve) => {
        finish = resolve
      })
  )
  const { router, user } = await renderPage(
    <TestForm label='First' onSubmit={onSubmit} />
  )
  await retype(user, 'First name', 'unsaved')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1))
  router.history.push('/other')
  const dialog = await screen.findByRole('alertdialog')
  await user.click(within(dialog).getByRole('button', { name: 'Stay' }))
  finish(false)
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled()
  )
  expect(screen.getByRole('textbox', { name: 'First name' })).toHaveValue(
    'unsaved'
  )
  expect(saveBar()).toHaveTextContent('Unsaved changes: 1')
})
