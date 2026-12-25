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
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Toaster } from 'sonner'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { api } from '@/lib/api'
import { formatQuota } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { SpeedBillingPanel } from '..'
import type { SpeedBillingDeadLetter, SpeedBillingStatus } from '../api'
import { disabledBillingModeFixture } from './mode-fixture'

const clients: QueryClient[] = []
const statusFixture: SpeedBillingStatus = {
  node_name: 'gateway-east',
  sampled_at: 1796688000,
  accounting: {
    enabled: true,
    consumer_running: false,
    enqueued: 125,
    applied: 101,
    duplicates: 2,
    direct_fallbacks: 3,
    failures: 1,
    lost: 0,
    dead_letters: 1,
    hold_fail_open: 4,
    hold_release_errors: 0,
    pending: 0,
    stream_length: 0,
    last_commit_unix: 1796687999,
    committed_batches: 10,
    committed_events: 101,
    commit_duration_ns: 25_000_000,
    subscription_period_skips: 0,
  },
  display_logs: {
    accepted: 130,
    written: 126,
    dropped: 1,
    failed: 1,
    batches: 7,
    failed_batches: 1,
    pending: 2,
    buffered_bytes: 4096,
    last_error_at: 1796687990,
  },
  tasks: { unknown_delivery_estimates: 2 },
  configuration: {
    workers: 4,
    batch_size: 128,
    flush_interval_ms: 20,
    stream_max_length: 500_000,
    balance_cache_ms: 1000,
    hold_ttl_seconds: 600,
    output_estimate_tokens: 131072,
  },
  main_pool: {
    max_open: 64,
    open: 8,
    in_use: 2,
    idle: 6,
    wait_count: 11,
    wait_duration_ms: 12,
  },
  log_pool: null,
  storage: {
    main_database_type: 'postgres',
    log_database_type: 'postgres',
    log_database_separate: false,
    redis_enabled: true,
    shadow_projection_enabled: false,
  },
  queue: {
    available: true,
    sampled_at: 1796688000,
    stream_length: 913,
    pending: 27,
    dead_letters: 1,
  },
}
const failedEvent: SpeedBillingDeadLetter = {
  id: '1796687999000-0',
  attempts: '3',
  error: 'database unavailable',
  event: {
    event_id: 'req-refund:adjustment:1',
    request_id: 'req-refund',
    user_id: 7,
    token_id: 8,
    quota: -500000,
    funding_source: 'wallet',
    model_name: 'gpt-test',
    created_at: 1796687999,
    adjustment: true,
  },
}

function renderPanel(
  options: {
    role?: number
    status?: SpeedBillingStatus
    rows?: SpeedBillingDeadLetter[]
    success?: boolean
  } = {}
) {
  const response = {
    status: structuredClone(options.status ?? statusFixture),
    rows: structuredClone(options.rows ?? [failedEvent]),
    success: options.success ?? true,
  }
  useAuthStore
    .getState()
    .auth.setUser({ id: 7, username: 'owner', role: options.role ?? 100 })
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: 0 },
      mutations: { retry: false },
    },
  })
  clients.push(client)
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/billing/speed/mode') {
      return { data: { success: true, data: disabledBillingModeFixture } }
    }
    if (url === '/api/billing/speed/status') {
      return {
        data: {
          success: response.success,
          data: response.status,
          message: response.success ? '' : 'status unavailable',
        },
      }
    }
    if (url === '/api/billing/speed/dead-letters') {
      return { data: { success: true, data: response.rows } }
    }
    throw new Error(`Unexpected request: ${url}`)
  })
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <SpeedBillingPanel />
      </TooltipProvider>
      <Toaster />
    </QueryClientProvider>
  )
  return { client, response, get, user: userEvent.setup() }
}

beforeEach(() => {
  useSystemConfigStore
    .getState()
    .setConfig({ currency: { ...DEFAULT_CURRENCY_CONFIG } })
})
afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
  useAuthStore.getState().auth.reset()
})

test.each([1, 10])(
  'role %i cannot load operational billing data or actions',
  (role) => {
    const { get } = renderPanel({ role })
    expect(get).not.toHaveBeenCalled()
    expect(screen.queryByText('Shared queue length')).not.toBeInTheDocument()
  }
)

test('separates shared queue samples from process counters and shows the configured storage', async () => {
  const { get } = renderPanel()
  expect(await screen.findByText('Node: gateway-east')).toBeVisible()
  expect(screen.getByText('913')).toBeVisible()
  expect(screen.getByText('27')).toBeVisible()
  expect(
    screen.getByText(
      'Cumulative counters reset when this process restarts. They are not cluster totals.'
    )
  ).toBeVisible()
  expect(screen.getByText('131,072 Tokens')).toBeVisible()
  expect(
    screen.getByText('ClickHouse log storage not configured')
  ).toBeVisible()
  expect(await screen.findByText(formatQuota(-500000))).toBeVisible()
  expect(screen.getByText('Adjustment')).toBeVisible()
  expect(
    screen.getByRole('switch', { name: 'Refresh every 5 seconds' })
  ).not.toBeChecked()
  expect(
    get.mock.calls.every(([url]) =>
      String(url).startsWith('/api/billing/speed/')
    )
  ).toBe(true)
})

test('an unavailable Redis sample stays unknown instead of displaying the process cache as a global zero', async () => {
  const status = structuredClone(statusFixture)
  status.queue = {
    available: false,
    sampled_at: status.sampled_at,
    stream_length: null,
    pending: null,
    dead_letters: null,
    error: 'consumer_group_missing',
  }
  renderPanel({ status, rows: [] })
  expect(
    await screen.findByText(
      'Shared queue metrics are unavailable. A zero backlog has not been confirmed.'
    )
  ).toBeVisible()
  expect(
    screen.getByText('The billing consumer group has not been created yet.')
  ).toBeVisible()
  expect(screen.queryByText('913')).not.toBeInTheDocument()
  expect(screen.getAllByText('—').length).toBeGreaterThanOrEqual(3)
})

test('failed status responses show a retry action without presenting cached counts as current', async () => {
  const { response, user } = renderPanel({ success: false })
  expect(
    await screen.findByText('Failed to load speed billing status')
  ).toBeVisible()
  expect(screen.queryByText('Shared queue length')).not.toBeInTheDocument()
  response.success = true
  response.status.storage.log_database_type = 'clickhouse'
  await user.click(screen.getByRole('button', { name: /retry/i }))
  expect(
    await screen.findByText('ClickHouse log storage configured')
  ).toBeVisible()
})

test('replay requires confirmation and suppresses duplicate clicks until the mutation completes', async () => {
  const { response, user, get } = renderPanel()
  let finish: (value: unknown) => void = () => undefined
  const post = vi.spyOn(api, 'post').mockImplementation(
    () =>
      new Promise((resolve) => {
        finish = resolve
      })
  )
  await user.click(
    await screen.findByRole('button', {
      name: 'Replay billing event 1796687999000-0',
    })
  )
  const dialog = await screen.findByRole('alertdialog', {
    name: 'Replay this billing event?',
  })
  expect(within(dialog).getByText(/req-refund:adjustment:1/)).toBeVisible()
  expect(post).not.toHaveBeenCalled()
  await user.click(within(dialog).getByRole('button', { name: 'Queue replay' }))
  expect(
    within(dialog).getByRole('button', { name: 'Queue replay' })
  ).toBeDisabled()
  await user.click(within(dialog).getByRole('button', { name: 'Queue replay' }))
  expect(post).toHaveBeenCalledExactlyOnceWith(
    '/api/billing/speed/dead-letters/1796687999000-0/replay',
    undefined,
    expect.objectContaining({ skipAuthRefresh: true })
  )
  response.rows = []
  finish({ data: { success: true } })
  expect(await screen.findByText('No billing dead letters')).toBeVisible()
  await waitFor(() =>
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  )
  expect(
    get.mock.calls.filter(([url]) => url === '/api/billing/speed/status')
  ).toHaveLength(2)
})

test('cancelling a replay leaves the shared queue untouched', async () => {
  const { user } = renderPanel()
  const post = vi.spyOn(api, 'post')
  await user.click(
    await screen.findByRole('button', {
      name: 'Replay billing event 1796687999000-0',
    })
  )
  const dialog = await screen.findByRole('alertdialog')
  await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
  await waitFor(() =>
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  )
  expect(post).not.toHaveBeenCalled()
})

test('a rejected replay keeps its error and confirmation visible', async () => {
  const { user } = renderPanel()
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: false, message: 'speed billing dead letter not found' },
  })
  await user.click(
    await screen.findByRole('button', {
      name: 'Replay billing event 1796687999000-0',
    })
  )
  const dialog = await screen.findByRole('alertdialog')
  await user.click(within(dialog).getByRole('button', { name: 'Queue replay' }))
  expect(
    await within(dialog).findByText('speed billing dead letter not found')
  ).toBeVisible()
  expect(dialog).toBeVisible()
  expect(
    screen.queryByText('Billing event queued for replay')
  ).not.toBeInTheDocument()
})

test('a removed dead letter cannot be confirmed from a stale dialog', async () => {
  const { client, response, user } = renderPanel()
  const post = vi.spyOn(api, 'post')
  await user.click(
    await screen.findByRole('button', {
      name: 'Replay billing event 1796687999000-0',
    })
  )
  const dialog = await screen.findByRole('alertdialog')
  response.rows = []
  await act(async () => {
    await client.invalidateQueries({
      queryKey: ['speed-billing-dead-letters', 7],
    })
  })
  await waitFor(() =>
    expect(
      within(dialog).getByRole('button', { name: 'Queue replay' })
    ).toBeDisabled()
  )
  await user.click(within(dialog).getByRole('button', { name: 'Queue replay' }))
  expect(post).not.toHaveBeenCalled()
})

test('leaving the super administrator role removes sensitive data and the open confirmation', async () => {
  const { user } = renderPanel()
  await user.click(
    await screen.findByRole('button', {
      name: 'Replay billing event 1796687999000-0',
    })
  )
  await screen.findByRole('alertdialog')
  act(() => {
    useAuthStore.getState().auth.setUser({ id: 8, username: 'member', role: 1 })
  })
  expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  expect(screen.queryByText('Node: gateway-east')).not.toBeInTheDocument()
})

test('replay all covers shared and durable failures after one confirmation', async () => {
  const status = structuredClone(statusFixture)
  status.failed = { dead_letters: 60, inbox_review: 3, total: 63 }
  const { response, user } = renderPanel({ status })
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { replayed: 62, skipped: 1, remaining: 1 } },
  })
  expect(
    await screen.findByText(
      '3 charges in the durable inbox stopped after repeated failures. They are not listed below, but Replay all includes them.'
    )
  ).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Replay all (63)' }))
  const dialog = await screen.findByRole('alertdialog', {
    name: 'Replay all failed charges?',
  })
  expect(post).not.toHaveBeenCalled()
  response.rows = []
  response.status.failed = { dead_letters: 0, inbox_review: 0, total: 0 }
  await user.click(within(dialog).getByRole('button', { name: 'Queue replay' }))
  expect(post).toHaveBeenCalledExactlyOnceWith(
    '/api/billing/speed/failed/replay',
    undefined,
    expect.objectContaining({ skipAuthRefresh: true })
  )
  expect(
    await screen.findByText('62 charges queued for replay')
  ).toBeInTheDocument()
  await waitFor(() =>
    expect(
      screen.queryByRole('button', { name: /^Replay all/ })
    ).not.toBeInTheDocument()
  )
})

test('an unreadable failure count offers no bulk replay', async () => {
  const status = structuredClone(statusFixture)
  status.failed = null
  renderPanel({ status })
  expect(
    await screen.findByRole('button', {
      name: 'Replay billing event 1796687999000-0',
    })
  ).toBeVisible()
  expect(
    screen.queryByRole('button', { name: /^Replay all/ })
  ).not.toBeInTheDocument()
})
