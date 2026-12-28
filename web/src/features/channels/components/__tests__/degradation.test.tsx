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
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { ChannelDegradation } from '../channel-degradation'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})
function show() {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelDegradation onOpenChange={() => {}} />
    </QueryClientProvider>
  )
}
it('shows mismatches independently of the sample threshold and filters by channel', async () => {
  const user = userEvent.setup()
  const row = {
    channel_id: 12,
    group: 'team',
    model: 'example',
    samples: 1,
    p50: 21,
    baseline: 0,
    drop: 0,
    seconds: 1,
    base_seconds: 0,
    state: 'mismatch',
    severity: 'red',
    mismatches: 1,
    statistical_state: 'insufficient',
    statistical_severity: 'none',
    invalid_declarations: 4,
  }
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        start: 0,
        end: 14400,
        rows: [
          row,
          {
            ...row,
            channel_id: 23,
            model: 'second',
            state: 'insufficient',
            severity: 'none',
            mismatches: 0,
            invalid_declarations: 0,
          },
        ],
      },
    },
  })
  show()
  expect(
    await screen.findByRole('cell', { name: /Upstream model mismatch/ })
  ).toBeInTheDocument()
  expect(screen.getAllByText('Insufficient samples or peers')).toHaveLength(2)
  expect(screen.getByText('Invalid model declarations')).toBeInTheDocument()
  await user.type(screen.getByRole('searchbox'), '23')
  expect(screen.queryByText('example')).not.toBeInTheDocument()
  expect(screen.getByText('second')).toBeInTheDocument()
  await user.type(screen.getByRole('searchbox'), 'x')
  expect(screen.getByText('No matching results')).toBeInTheDocument()
})
it('shows a query failure without treating it as empty data', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: false, message: 'unavailable' },
  })
  show()
  expect(
    await screen.findByText('Channel quality query failed')
  ).toBeInTheDocument()
  expect(screen.queryByText('Healthy')).not.toBeInTheDocument()
})

it('explains empty results in Chinese and updates labels when the locale changes', async () => {
  const i18n = createInstance()
  await i18n.init({
    lng: 'zhCN',
    resources: {
      zhCN: (await import('@/i18n/locales/zh.json')).default,
      en: (await import('@/i18n/locales/en.json')).default,
    },
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { start: 0, end: 14400, rows: [] } },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={new QueryClient()}>
        <ChannelDegradation onOpenChange={() => {}} />
      </QueryClientProvider>
    </I18nextProvider>
  )
  expect(
    await screen.findByRole('dialog', { name: '降智检测' })
  ).toBeInTheDocument()
  expect(await screen.findByText('样本或同行渠道不足')).toBeInTheDocument()
  await i18n.changeLanguage('en')
  expect(
    await screen.findByRole('dialog', { name: 'Degradation detection' })
  ).toBeInTheDocument()
})

it('paginates large reports and searches across pages', async () => {
  const user = userEvent.setup()
  const rows = Array.from({ length: 51 }, (_, i) => ({
    channel_id: i + 1,
    group: 'team',
    model: `model-${i}`,
    samples: 1,
    p50: 1,
    baseline: 0,
    seconds: 1,
    base_seconds: 0,
    mismatches: 0,
    invalid_declarations: 0,
    state: 'insufficient',
    severity: 'none',
  }))
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { start: 0, end: 14400, rows } },
  })
  show()
  expect(await screen.findByText('model-0')).toBeInTheDocument()
  expect(screen.queryByText('model-50')).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Next' }))
  expect(screen.getByText('model-50')).toBeInTheDocument()
  await user.type(screen.getByRole('searchbox'), 'model-0')
  expect(screen.getByText('model-0')).toBeInTheDocument()
})
