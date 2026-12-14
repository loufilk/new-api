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
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { USDT_ADMIN_QUERY_KEY } from '../usdt-settings-api'
import { UsdtSettingsSection } from '../usdt-settings-section'

const policy = {
  enabled: false,
  min_amount: '10.00',
  max_amount: '10000.00',
  configured: true,
  networks: [
    { id: 'bsc', enabled: false, bonus_bps: 0 },
    { id: 'polygon', enabled: false, bonus_bps: 0 },
    { id: 'tron', enabled: false, bonus_bps: 0 },
  ],
}

function renderUsdt(
  options: { configured?: boolean; compliance?: boolean } = {}
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: { ...policy, configured: options.configured ?? true },
    },
  })
  render(
    <QueryClientProvider client={client}>
      <UsdtSettingsSection complianceConfirmed={options.compliance ?? true} />
    </QueryClientProvider>
  )
  return { user: userEvent.setup(), get, client }
}

const trigger = () => screen.getByRole('button', { name: 'USDT recharge' })
const settings = () => screen.findByRole('form', { name: 'USDT recharge' })
afterEach(() => vi.restoreAllMocks())

describe('administrator USDT recharge settings', () => {
  it('loads initially inactive, zero-bonus settings when opened by keyboard', async () => {
    const { user, get } = renderUsdt()
    expect(trigger()).toHaveAttribute('aria-expanded', 'false')
    expect(get).not.toHaveBeenCalled()
    await user.tab()
    expect(trigger()).toHaveFocus()
    await user.keyboard('{Enter}')
    const form = await settings()
    expect(trigger()).toHaveAttribute('aria-expanded', 'true')
    expect(get).toHaveBeenCalledWith('/api/option/usdt', expect.any(Object))
    expect(
      within(form).getByRole('switch', { name: 'Enable USDT recharge' })
    ).not.toBeChecked()
    expect(
      within(form).getByRole('textbox', { name: 'USDT-BSC bonus (%)' })
    ).toHaveValue('0.00')
    expect(
      within(form).getByRole('button', { name: 'Save USDT settings' })
    ).toBeDisabled()
    expect(form.querySelector('input[type="password"]')).toBeNull()
  })

  it('writes only the USDT policy and exact basis points when saving', async () => {
    const { user } = renderUsdt()
    const expected = {
      enabled: true,
      min_amount: '10.00',
      max_amount: '10000.00',
      networks: [
        { id: 'bsc', enabled: false, bonus_bps: 0 },
        { id: 'polygon', enabled: true, bonus_bps: 103 },
        { id: 'tron', enabled: false, bonus_bps: 0 },
      ],
    }
    const put = vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: true, data: { ...expected, configured: true } },
    })
    await user.click(trigger())
    const form = within(await settings())
    await user.click(form.getByRole('switch', { name: 'Enable USDT recharge' }))
    await user.click(form.getByRole('switch', { name: 'USDT-POLYGON' }))
    const bonus = form.getByRole('textbox', { name: 'USDT-POLYGON bonus (%)' })
    await user.clear(bonus)
    await user.type(bonus, '1.03')
    const save = form.getByRole('button', { name: 'Save USDT settings' })
    await user.click(save)
    await waitFor(() => expect(save).toBeDisabled())
    expect(put).toHaveBeenCalledExactlyOnceWith('/api/option/usdt', expected)
  })

  it('keeps a saved policy when an older refresh finishes after the write', async () => {
    const { user, get, client } = renderUsdt()
    const saved = { ...policy, min_amount: '22.50' }
    const put = vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: true, data: saved },
    })
    await user.click(trigger())
    const form = within(await settings())
    const minimum = form.getByRole('textbox', {
      name: 'Minimum recharge (CNY)',
    })
    await user.clear(minimum)
    await user.type(minimum, '22.5')
    await user.click(trigger())

    // Emulate a transport that delivers its old snapshot even after cancellation.
    let finishRefresh!: () => void
    get.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finishRefresh = () =>
            resolve({ data: { success: true, data: policy } })
        })
    )
    await user.click(trigger())
    await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
    const save = form.getByRole('button', { name: 'Save USDT settings' })
    await user.click(save)
    await waitFor(() => expect(minimum).toHaveValue('22.50'))
    expect(put).toHaveBeenCalledTimes(1)
    await act(async () => {
      finishRefresh()
    })
    await waitFor(() => expect(client.isFetching()).toBe(0))
    expect(client.getQueryData(USDT_ADMIN_QUERY_KEY)).toEqual(saved)
    expect(minimum).toHaveValue('22.50')
    expect(save).toBeDisabled()

    // Only the obsolete refresh was discarded, not subsequent server changes.
    get.mockResolvedValueOnce({
      data: { success: true, data: { ...saved, min_amount: '31.00' } },
    })
    await user.click(trigger())
    await user.click(trigger())
    await waitFor(() => expect(minimum).toHaveValue('31.00'))
  })

  it.each([
    [{ configured: false }, 'Gateway configuration missing'],
    [
      { compliance: false },
      'Confirm the payment compliance terms before enabling USDT.',
    ],
  ] as const)(
    'blocks activation when a prerequisite is missing (%s)',
    async (options, message) => {
      const { user } = renderUsdt(options)
      await user.click(trigger())
      const form = within(await settings())
      const toggle = form.getByRole('switch', { name: 'Enable USDT recharge' })
      expect(toggle).toHaveAttribute('aria-disabled', 'true')
      await user.click(toggle)
      expect(toggle).not.toBeChecked()
      expect(form.getByText(message)).toBeVisible()
    }
  )

  it.each([
    ['Maximum recharge (CNY)', '9.99', 'Maximum cannot be lower than minimum.'],
    [
      'Minimum recharge (CNY)',
      '0.01',
      'Enter 0.02 to 1,000,000 CNY with up to two decimal places.',
    ],
  ])(
    'reports invalid %s input %s without sending a write',
    async (label, value, message) => {
      const { user } = renderUsdt()
      const put = vi.spyOn(api, 'put')
      await user.click(trigger())
      const form = within(await settings())
      const input = form.getByRole('textbox', { name: label })
      await user.clear(input)
      await user.type(input, value)
      await user.click(form.getByRole('button', { name: 'Save USDT settings' }))
      expect(await form.findByText(message)).toBeVisible()
      expect(input).toHaveAttribute('aria-invalid', 'true')
      expect(put).not.toHaveBeenCalled()
    }
  )

  it('requires at least one network before enabling', async () => {
    const { user } = renderUsdt()
    const put = vi.spyOn(api, 'put')
    await user.click(trigger())
    const form = within(await settings())
    await user.click(form.getByRole('switch', { name: 'Enable USDT recharge' }))
    await user.click(form.getByRole('button', { name: 'Save USDT settings' }))
    expect(
      await form.findByText('Enable at least one USDT network.')
    ).toBeVisible()
    expect(put).not.toHaveBeenCalled()
  })

  it('preserves the draft when the server rejects the update', async () => {
    const { user } = renderUsdt()
    vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: false, message: 'The policy changed.' },
    })
    await user.click(trigger())
    const form = within(await settings())
    const minimum = form.getByRole('textbox', {
      name: 'Minimum recharge (CNY)',
    })
    await user.clear(minimum)
    await user.type(minimum, '22.50')
    await user.click(form.getByRole('button', { name: 'Save USDT settings' }))
    expect(await form.findByRole('alert')).toHaveTextContent(
      'The policy changed.'
    )
    expect(minimum).toHaveValue('22.50')
  })
})

it('shows deployment gaps and the callback without exposing a credential input', async () => {
  const { user, get } = renderUsdt({ configured: false })
  get.mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        ...policy,
        configured: false,
        missing_settings: ['USDT_GMPAY_SECRET'],
        notify_url: 'https://merchant.example/api/user/usdt/notify',
      },
    },
  })
  await user.click(trigger())
  const form = within(await settings())
  expect(form.getByText('USDT_GMPAY_SECRET')).toBeVisible()
  expect(
    form.getByText('https://merchant.example/api/user/usdt/notify')
  ).toBeVisible()
  expect(
    form.getByRole('switch', { name: 'Enable USDT recharge' })
  ).toHaveAttribute('aria-disabled', 'true')
})

it('keeps the settings draft while looking up receipts without saving or polling a charge', async () => {
  const { user, get } = renderUsdt()
  const post = vi.spyOn(api, 'post')
  const put = vi.spyOn(api, 'put')
  await user.click(trigger())
  const field = within(await settings()).getByRole('textbox', {
    name: 'Minimum recharge (CNY)',
  })
  await user.clear(field)
  await user.type(field, '37.50')
  const id = 'a'.repeat(32)
  get.mockResolvedValue({
    data: {
      success: true,
      data: [
        {
          id,
          user_id: 81,
          network: 'tron',
          status: 'review',
          amount: '100.25',
          usdt_amount: '14.230007',
          bonus: '1.02',
          created_at: 1800000000,
          completed_at: 0,
        },
      ],
    },
  })
  await user.click(screen.getByRole('tab', { name: 'USDT orders' }))
  expect(await screen.findByText('14.230007')).toBeVisible()
  const query = screen.getByRole('textbox', { name: 'Order ID or user ID' })
  await user.type(query, '81{Enter}')
  await waitFor(() =>
    expect(get).toHaveBeenCalledWith(
      '/api/option/usdt/orders',
      expect.objectContaining({ params: { q: '81', review: undefined } })
    )
  )
  await user.click(screen.getByRole('switch', { name: 'Manual review' }))
  await waitFor(() =>
    expect(get).toHaveBeenCalledWith(
      '/api/option/usdt/orders',
      expect.objectContaining({ params: { q: '81', review: '1' } })
    )
  )
  await user.clear(query)
  await user.type(query, 'invalid{Enter}')
  expect(query).toHaveAttribute('aria-invalid', 'true')
  expect(screen.getByRole('button', { name: 'Search' })).toBeDisabled()
  await user.click(screen.getByRole('tab', { name: 'Payment settings' }))
  expect(field).toHaveValue('37.50')
  expect(field).toBeVisible()
  expect(post).not.toHaveBeenCalled()
  expect(put).not.toHaveBeenCalled()
})

it('applies the current order input and review filter together, even before Search', async () => {
  const { user, get } = renderUsdt()
  await user.click(trigger())
  await settings()
  get.mockResolvedValue({ data: { success: true, data: [] } })
  await user.click(screen.getByRole('tab', { name: 'USDT orders' }))
  await screen.findByText('No matching orders')
  const query = screen.getByRole('textbox', { name: 'Order ID or user ID' })
  const review = screen.getByRole('switch', { name: 'Manual review' })
  await user.type(query, '81{Enter}')
  await waitFor(() =>
    expect(get).toHaveBeenLastCalledWith(
      '/api/option/usdt/orders',
      expect.objectContaining({ params: { q: '81', review: undefined } })
    )
  )
  get.mockClear()
  const id = 'b'.repeat(32)
  await user.clear(query)
  await user.type(query, ` ${id} `)
  await user.click(review)
  await waitFor(() =>
    expect(get).toHaveBeenCalledExactlyOnceWith(
      '/api/option/usdt/orders',
      expect.objectContaining({ params: { q: id, review: '1' } })
    )
  )
  expect(screen.getByRole('button', { name: 'Refresh' })).toBeVisible()
  await user.clear(query)
  await user.type(query, 'invalid')
  expect(review).toHaveAttribute('aria-disabled', 'true')
  await user.click(review)
  expect(review).toBeChecked()
  expect(get).toHaveBeenCalledTimes(1)
  await user.click(screen.getByRole('button', { name: 'Reset' }))
  await waitFor(() =>
    expect(get).toHaveBeenLastCalledWith(
      '/api/option/usdt/orders',
      expect.objectContaining({ params: { q: undefined, review: undefined } })
    )
  )
  expect(query).toHaveValue('')
  expect(review).not.toBeChecked()
})
