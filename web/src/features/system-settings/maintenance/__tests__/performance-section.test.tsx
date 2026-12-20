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
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { useState } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { PerformanceSection } from '../performance-section'

const MB = 1024 * 1024
const GB = 1024 * MB

type FixtureProps = {
  monitorEnabled: boolean
  releaseRequestPayload?: boolean
  bodyMemoryFirst?: boolean
}

function Fixture(props: FixtureProps) {
  const [container, setContainer] = useState<HTMLDivElement | null>(null)
  return (
    <>
      <div ref={setContainer} />
      <SettingsPageProvider actionsContainer={container}>
        <PerformanceSection
          defaultValues={{
            'performance_setting.disk_cache_enabled': true,
            'performance_setting.disk_cache_threshold_mb': 10,
            'performance_setting.disk_cache_max_size_mb': 1024,
            'performance_setting.disk_cache_path': '',
            'performance_setting.monitor_enabled': props.monitorEnabled,
            'performance_setting.monitor_cpu_threshold': 90,
            'performance_setting.monitor_memory_threshold': 90,
            'performance_setting.monitor_disk_threshold': 95,
            'performance_setting.monitor_go_memory_threshold': 85,
            'performance_setting.body_memory_budget_mb': 0,
            'performance_setting.body_read_grace_seconds': 30,
            'performance_setting.body_read_min_rate_kb': 32,
            'performance_setting.user_max_inflight': 0,
            'performance_setting.arrears_reject_threshold': 20,
            'performance_setting.release_request_payload_enabled':
              props.releaseRequestPayload ?? true,
            'performance_setting.body_memory_first_enabled':
              props.bodyMemoryFirst ?? false,
          }}
        />
      </SettingsPageProvider>
    </>
  )
}

function renderSection(
  monitorEnabled = true,
  releaseRequestPayload?: boolean,
  bodyMemoryFirst?: boolean
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <Fixture
        monitorEnabled={monitorEnabled}
        releaseRequestPayload={releaseRequestPayload}
        bodyMemoryFirst={bodyMemoryFirst}
      />
    </QueryClientProvider>
  )
}

function mockStats(stats: {
  cache_stats?: Record<string, number>
  memory_stats?: Record<string, number>
}) {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: stats },
  })
}

const memoryStats = {
  alloc: 300 * MB,
  total_alloc: 900 * MB,
  sys: 600 * MB,
  num_gc: 12,
  num_goroutine: 40,
}

const cacheStats = {
  current_disk_usage_bytes: 0,
  disk_cache_max_bytes: 1024 * MB,
  active_disk_files: 0,
  disk_cache_hits: 0,
  current_memory_usage_bytes: 64 * MB,
  active_memory_buffers: 3,
  memory_cache_hits: 7,
}

beforeEach(() => {
  mockStats({})
  vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
})

afterEach(async () => {
  vi.restoreAllMocks()
  await i18next.changeLanguage('en')
})

test.each([
  ['Go Memory Threshold (%)', 'monitor_go_memory_threshold', '70', 70],
  ['Request Body Memory Budget (MB)', 'body_memory_budget_mb', '-1', -1],
  ['Upload Grace Period (seconds)', 'body_read_grace_seconds', '1', 1],
  ['Minimum Upload Rate (KB/s)', 'body_read_min_rate_kb', '64', 64],
  ['Max Requests in Progress per User', 'user_max_inflight', '200', 200],
  ['Exhausted Balance Refusal Threshold', 'arrears_reject_threshold', '0', 0],
])(
  'changing only "%s" saves the %s option and nothing else',
  async (label, option, typed, saved) => {
    const user = userEvent.setup()
    renderSection()

    fireEvent.change(await screen.findByRole('spinbutton', { name: label }), {
      target: { value: typed },
    })
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => expect(api.put).toHaveBeenCalledTimes(1))
    expect(api.put).toHaveBeenCalledWith('/api/option/', {
      key: `performance_setting.${option}`,
      value: saved,
    })
  }
)

test.each([
  { stored: undefined, checked: true },
  { stored: false, checked: false },
])(
  'payload release with stored value $stored starts at $checked and saves only the toggled option',
  async ({ stored, checked }) => {
    const user = userEvent.setup()
    renderSection(true, stored)
    const toggle = await screen.findByRole('switch', {
      name: 'Release Decoded Request Data',
    })
    if (checked) expect(toggle).toBeChecked()
    else expect(toggle).not.toBeChecked()

    await user.click(toggle)
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => expect(api.put).toHaveBeenCalledTimes(1))
    expect(api.put).toHaveBeenCalledWith('/api/option/', {
      key: 'performance_setting.release_request_payload_enabled',
      value: !checked,
    })
  }
)

test.each([
  { stored: undefined, checked: false },
  { stored: true, checked: true },
])(
  'memory-first body storage with stored value $stored starts at $checked and saves only the toggled option',
  async ({ stored, checked }) => {
    const user = userEvent.setup()
    renderSection(true, true, stored)
    const toggle = await screen.findByRole('switch', {
      name: 'Keep Large Request Bodies in Memory',
    })
    if (checked) expect(toggle).toBeChecked()
    else expect(toggle).not.toBeChecked()

    await user.click(toggle)
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => expect(api.put).toHaveBeenCalledTimes(1))
    expect(api.put).toHaveBeenCalledWith('/api/option/', {
      key: 'performance_setting.body_memory_first_enabled',
      value: !checked,
    })
  }
)

test.each([
  ['Go Memory Threshold (%)', '101', /too big/i],
  ['Go Memory Threshold (%)', '-1', /too small/i],
  ['Request Body Memory Budget (MB)', '-2', /too small/i],
  ['Minimum Upload Rate (KB/s)', '-1', /too small/i],
  ['Max Requests in Progress per User', '1.5', /expected int/i],
])(
  'saving "%s" as %s shows a field error and sends nothing',
  async (label, typed, message) => {
    const user = userEvent.setup()
    renderSection()
    const input = await screen.findByRole('spinbutton', { name: label })

    fireEvent.change(input, { target: { value: typed } })
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => expect(input).toHaveAttribute('aria-invalid', 'true'))
    expect(input).toHaveAccessibleDescription(expect.stringMatching(message))
    expect(api.put).not.toHaveBeenCalled()
  }
)

test('the Go memory threshold cannot be edited while monitoring is off, unlike the overload limits', async () => {
  renderSection(false)

  expect(
    await screen.findByRole('spinbutton', { name: 'Go Memory Threshold (%)' })
  ).toBeDisabled()
  expect(
    screen.getByRole('spinbutton', { name: 'Request Body Memory Budget (MB)' })
  ).toBeEnabled()
})

test('a memory budget puts the in-memory body size against it as text and a progress bar', async () => {
  mockStats({
    cache_stats: { ...cacheStats, memory_budget_bytes: 256 * MB },
  })
  renderSection()

  expect(
    await screen.findByText('Current Cache Size: 64 MB / 256 MB')
  ).toBeVisible()
  expect(
    screen.getByRole('progressbar', { name: 'Request Body Memory Cache' })
  ).toHaveAttribute('aria-valuenow', '25')
})

test('an unlimited memory budget shows the body size as unlimited without a progress bar', async () => {
  mockStats({ cache_stats: { ...cacheStats, memory_budget_bytes: 0 } })
  renderSection()

  expect(
    await screen.findByText('Current Cache Size: 64 MB / Unlimited')
  ).toBeVisible()
  expect(
    screen.queryByRole('progressbar', { name: 'Request Body Memory Cache' })
  ).not.toBeInTheDocument()
})

test('a gateway that reports no budget and no Go memory figures shows the body size alone', async () => {
  mockStats({ cache_stats: cacheStats, memory_stats: memoryStats })
  renderSection()

  expect(await screen.findByText('Current Cache Size: 64 MB')).toBeVisible()
  expect(screen.queryByText('Go Memory Usage:')).not.toBeInTheDocument()
  expect(screen.queryByText('GC CPU Usage:')).not.toBeInTheDocument()
})

test('the disk cache tile shows cumulative writes when the gateway reports them', async () => {
  mockStats({
    cache_stats: {
      ...cacheStats,
      disk_written_bytes: 16.7 * GB,
      disk_written_files: 8312,
    },
  })
  renderSection()

  expect(
    await screen.findByText('Written since start: 16.7 GB in 8,312 files')
  ).toBeVisible()
})

test('the disk cache tile omits cumulative writes for an older gateway', async () => {
  mockStats({ cache_stats: cacheStats })
  renderSection()

  await screen.findByText('Request Body Disk Cache')
  expect(screen.queryByText(/Written since start/)).not.toBeInTheDocument()
})

test('with GOMEMLIMIT set, the memory tile shows Go memory as a share of the limit and the GC CPU share', async () => {
  mockStats({
    memory_stats: {
      ...memoryStats,
      go_memory_limit: 4 * GB,
      go_memory_usage: 42.5,
      gc_cpu_usage: 3.25,
    },
  })
  renderSection()

  expect(await screen.findByText('42.5% of 4 GB')).toBeVisible()
  expect(screen.getByText('3.25%')).toBeVisible()
})

test('with GOMEMLIMIT at 0, the memory tile says the limit is not set instead of a share', async () => {
  mockStats({
    memory_stats: {
      ...memoryStats,
      go_memory_limit: 0,
      go_memory_usage: 0,
      gc_cpu_usage: 0,
    },
  })
  renderSection()

  expect(await screen.findByText('GOMEMLIMIT not set')).toBeVisible()
  expect(screen.queryByText(/% of/)).not.toBeInTheDocument()
})

test('switching the interface language reformats the Go memory share', async () => {
  mockStats({
    memory_stats: {
      ...memoryStats,
      go_memory_limit: 4 * GB,
      go_memory_usage: 42.5,
      gc_cpu_usage: 3.25,
    },
  })
  renderSection()
  await screen.findByText('42.5% of 4 GB')

  await i18next.changeLanguage('fr')

  expect(await screen.findByText('42,5% of 4 GB')).toBeVisible()
  expect(screen.getByText('3,25%')).toBeVisible()
})
