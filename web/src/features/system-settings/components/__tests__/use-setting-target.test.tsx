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
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import { useRef, useState, type ReactNode } from 'react'
import {
  afterEach,
  beforeEach,
  expect,
  it,
  vi,
  type MockInstance,
} from 'vitest'

import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { useSettingTarget, type SettingTarget } from '../use-setting-target'

let scrollIntoView: MockInstance<Element['scrollIntoView']>

beforeEach(() => {
  scrollIntoView = vi.spyOn(HTMLElement.prototype, 'scrollIntoView')
})

afterEach(cleanup)

function Field(props: { name: string; id?: string }) {
  const id = props.id ?? props.name
  return (
    <div data-slot='form-item' data-testid={id}>
      <label htmlFor={id}>{props.name}</label>
      <input id={id} />
    </div>
  )
}

async function visit(target: SettingTarget, page: ReactNode) {
  function Block() {
    const ref = useRef<HTMLDivElement>(null)
    useSettingTarget(ref, true)
    return <div ref={ref}>{page}</div>
  }
  const router = createRouter({
    routeTree: createRootRoute({ component: Block }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  render(<RouterProvider router={router} />)
  const go = (setting: SettingTarget) =>
    act(() => router.navigate({ to: '/', state: { setting } }))
  await go(target)
  return { go }
}

function expectFound(id: string) {
  expect(screen.getByTestId(id)).toHaveAttribute('data-setting-found')
}

it('scrolls to the setting, highlights it and puts the cursor in it', async () => {
  const { go } = await visit(
    { name: 'SMTP Host' },
    <>
      <Field name='Port' />
      <Field name='SMTP Host' />
    </>
  )
  expectFound('SMTP Host')
  expect(screen.getByTestId('Port')).not.toHaveAttribute('data-setting-found')
  expect(screen.getByRole('textbox', { name: 'SMTP Host' })).toHaveFocus()
  expect(scrollIntoView).toHaveBeenCalledOnce()

  await go({ name: 'Port' })
  expectFound('Port')
})

it('finds a setting that appears after the page loaded', async () => {
  function LoadingPage() {
    const [ready, setReady] = useState(false)
    return ready ? (
      <Field name='SMTP Host' />
    ) : (
      <button type='button' onClick={() => setReady(true)}>
        Finish loading
      </button>
    )
  }
  await visit({ name: 'SMTP Host' }, <LoadingPage />)
  expect(scrollIntoView).not.toHaveBeenCalled()

  fireEvent.click(screen.getByRole('button', { name: 'Finish loading' }))

  await waitFor(() => expectFound('SMTP Host'))
})

it('opens the tab and ignores the same name in another tab', async () => {
  await visit(
    { name: 'API key', inside: 'Creem' },
    <Tabs defaultValue='stripe'>
      <TabsList>
        <TabsTrigger value='stripe'>Stripe</TabsTrigger>
        <TabsTrigger value='creem'>Creem</TabsTrigger>
      </TabsList>
      <TabsContent value='stripe' keepMounted>
        <Field name='API key' id='stripe-key' />
      </TabsContent>
      <TabsContent value='creem' keepMounted>
        <Field name='API key' id='creem-key' />
      </TabsContent>
    </Tabs>
  )

  await waitFor(() => expectFound('creem-key'))
  expect(screen.getByRole('tab', { name: 'Creem' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
  expect(screen.getByTestId('stripe-key')).not.toHaveAttribute(
    'data-setting-found'
  )
})

it('points at the setting that hides the one searched for', async () => {
  await visit(
    { name: 'SMTP Host', shownBy: 'Email sending method' },
    <Field name='Email sending method' />
  )
  expectFound('Email sending method')
})

it('points at the switch while the setting itself is hidden', async () => {
  const { go } = await visit(
    { name: 'Retention days', shownBy: 'Collect metrics' },
    <>
      <Field name='Collect metrics' />
      <Field name='SMTP Host' />
    </>
  )
  expectFound('Collect metrics')

  // The switch can hide the whole tab as well.
  await go({ name: 'API key', inside: 'Creem', shownBy: 'SMTP Host' })
  expectFound('SMTP Host')
})
