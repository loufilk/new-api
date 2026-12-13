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
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef, type ComponentProps } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import type { BillingUsageSchema } from '@/features/pricing/types'
import { api } from '@/lib/api'
import { usePricingPreferencesStore } from '@/stores/pricing-preferences-store'

import {
  ModelPricingEditorPanel,
  ModelPricingSheet,
  type ModelPricingEditorPanelHandle,
  type ModelRatioData,
} from '../model-pricing-sheet'

const clients: QueryClient[] = []

beforeEach(() => {
  localStorage.clear()
  usePricingPreferencesStore.setState({ currency: 'USD' })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: [], vendors: [] },
  })
  vi.spyOn(api, 'post').mockImplementation(async (_url, body) => ({
    data: {
      success: true,
      data: {
        effective: (body as { pricing: Record<string, unknown> }).pricing,
        cache_write_mode: 'none',
      },
    },
  }))
})

afterEach(async () => {
  cleanup()
  for (const client of clients.splice(0)) {
    await client.cancelQueries()
    client.clear()
  }
  usePricingPreferencesStore.setState({ currency: 'USD' })
  localStorage.clear()
})

function renderEditor(props: ComponentProps<typeof ModelPricingEditorPanel>) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  clients.push(client)
  const ref = createRef<ModelPricingEditorPanelHandle>()
  const content = (next: ComponentProps<typeof ModelPricingEditorPanel>) => (
    <QueryClientProvider client={client}>
      <ModelPricingEditorPanel {...next} ref={ref} />
    </QueryClientProvider>
  )
  const view = render(content(props))
  return {
    ref,
    rerender: (next: ComponentProps<typeof ModelPricingEditorPanel>) =>
      view.rerender(content(next)),
  }
}

it('keeps an explicit zero price and the edited draft across metadata refreshes', async () => {
  const saved: ModelRatioData = {
    name: 'saved-model',
    billingMode: 'per-request',
    price: '0',
  }
  const editor = renderEditor({ editData: saved })
  const price = screen.getByRole('textbox', { name: 'Fixed price' })
  expect(price).toHaveValue('0')
  fireEvent.change(price, { target: { value: '0.125' } })
  editor.rerender({ editData: saved, usageSchema: {} })
  expect(screen.getByRole('textbox', { name: 'Fixed price' })).toHaveValue(
    '0.125'
  )
  await act(async () => {
    expect(await editor.ref.current?.commitDraft()).toMatchObject({
      name: 'saved-model',
      billingMode: 'per-request',
      price: '0.125',
    })
  })
})

it('loads the next saved model and clears the previous invalid local amount', async () => {
  const editor = renderEditor({
    editData: { name: 'first-model', billingMode: 'per-request', price: '1' },
  })
  fireEvent.change(screen.getByRole('textbox', { name: 'Fixed price' }), {
    target: { value: '9'.repeat(309) },
  })
  await act(async () => {
    expect(await editor.ref.current?.commitDraft()).toBeNull()
  })
  editor.rerender({
    editData: { name: 'next-model', billingMode: 'per-request', price: '0' },
  })
  expect(screen.getByRole('textbox', { name: 'Model name' })).toHaveValue(
    'next-model'
  )
  expect(screen.getByRole('textbox', { name: 'Fixed price' })).toHaveValue('0')
  await act(async () => {
    expect(await editor.ref.current?.commitDraft()).toMatchObject({
      name: 'next-model',
      billingMode: 'per-request',
      price: '0',
    })
  })
})

it('applies arriving task metadata once and preserves the later manual mode choice', async () => {
  const saved: ModelRatioData = { name: 'task-model', billingMode: 'per-token' }
  const schema: BillingUsageSchema = {
    seconds: { type: 'number', unit: 'second' },
  }
  const editor = renderEditor({ editData: saved })
  const user = userEvent.setup()
  await user.click(
    screen.getByRole('tab', { name: 'Per-request (deprecated)' })
  )
  editor.rerender({ editData: saved, usageSchema: schema })
  expect(screen.getByRole('tab', { name: 'Expression' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
  await user.click(
    screen.getByRole('tab', { name: 'Per-request (deprecated)' })
  )
  editor.rerender({ editData: saved, usageSchema: { ...schema } })
  expect(
    screen.getByRole('tab', { name: 'Per-request (deprecated)' })
  ).toHaveAttribute('aria-selected', 'true')
})

it('starts a fresh saved draft when the pricing sheet closes and immediately reopens', () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  const saved: ModelRatioData = {
    name: 'sheet-model',
    billingMode: 'per-request',
    price: '1',
  }
  const content = (open: boolean) => (
    <QueryClientProvider client={client}>
      <ModelPricingSheet
        open={open}
        onOpenChange={() => undefined}
        editData={saved}
      />
    </QueryClientProvider>
  )
  const view = render(content(true))
  fireEvent.change(screen.getByRole('textbox', { name: 'Fixed price' }), {
    target: { value: '2' },
  })
  view.rerender(content(false))
  view.rerender(content(true))
  expect(screen.getByRole('textbox', { name: 'Fixed price' })).toHaveValue('1')
})
