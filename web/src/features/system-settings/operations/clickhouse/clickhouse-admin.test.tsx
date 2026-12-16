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
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { ClickHouseAdminPage } from './index'

const endpoint = '/api/option/clickhouse/status'
const sampledAt = '2026-12-10T08:00:00Z'
const exportScope =
  'Log reads and the producer setting do not confirm delivery. Unknown does not mean the queue is empty or reconciliation passed.'

function queryPage() {
  const client = new QueryClient()
  return render(
    <QueryClientProvider client={client}>
      <ClickHouseAdminPage />
    </QueryClientProvider>
  )
}

function expectFact(label: string, value: string) {
  const term = screen.getByText(label, { selector: 'dt' })
  expect(term.nextElementSibling).toHaveTextContent(value)
}

beforeEach(() => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'fixture-root', role: ROLE.SUPER_ADMIN })
})

afterEach(() => {
  useAuthStore.getState().auth.setUser(null)
  vi.restoreAllMocks()
})

describe('ClickHouse admin status', () => {
  it.each([ROLE.ADMIN, ROLE.USER, ROLE.GUEST])(
    'does not fetch status for role %s',
    (role) => {
      useAuthStore.getState().auth.setUser({ id: 2, username: 'fixture', role })
      const get = vi.spyOn(api, 'get')
      queryPage()
      expect(get).not.toHaveBeenCalled()
      expect(screen.queryByText('ClickHouse')).toBeNull()
      expect(screen.queryByText(exportScope)).toBeNull()
    }
  )

  it('keeps storage, worker availability, and reconciliation distinct', async () => {
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: {
          sampled_at: sampledAt,
          display_logs: {
            backend: 'clickhouse',
            separate_database: true,
            retention_days: 0,
            connection_state: 'reachable',
          },
          analytics_export: {
            pg_producer_enabled: true,
            worker_state: 'running',
            pending: 0,
            last_success_at: sampledAt,
            password: 'DO-NOT-RENDER',
          },
          reconciliation: { state: 'not_run', last_checked_at: null },
        },
      },
    })
    queryPage()
    await screen.findByRole('heading', { name: 'Usage log storage' })
    expect(
      screen.getByRole('heading', { name: 'Billing analytics export' })
    ).toBeVisible()
    expectFact('Log database', 'ClickHouse')
    expectFact('Log connection status', 'Reachable')
    expectFact('Configured retention (days)', 'Disabled')
    expect(screen.getByText(exportScope)).toBeVisible()
    expectFact('PostgreSQL billing event producer', 'Enabled')
    expectFact('Export worker status', 'Unknown')
    expectFact('Pending exports', 'Unknown')
    expectFact('Last successful export', 'Unknown')
    expectFact('Reconciliation status', 'Unknown')
    expectFact('Last reconciliation check', 'Unknown')
    expect(
      screen.getByText('Last log connection check').nextElementSibling
        ?.firstElementChild
    ).toHaveAttribute('datetime', sampledAt)
    expect(screen.queryByText('DO-NOT-RENDER')).toBeNull()
    expect(get).toHaveBeenCalledExactlyOnceWith(
      endpoint,
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    )
  })

  it('shows a passive log read without upgrading connection or billing status', async () => {
    const payload = (
      readAt: string | null,
      duration?: number | null,
      withRemaining = true
    ) => ({
      data: {
        success: true,
        data: {
          sampled_at: null,
          display_logs: {
            backend: 'clickhouse',
            connection_state: 'unknown',
            last_successful_page_read_at: readAt,
            ...(withRemaining
              ? { successful_page_read_remaining_ms: 60_000 }
              : {}),
            ...(duration === undefined
              ? {}
              : { last_successful_page_read_duration_ms: duration }),
          },
          analytics_export: { worker_state: 'unknown', last_success_at: null },
          reconciliation: { state: 'unknown', last_checked_at: null },
        },
      },
    })
    const oldServer = payload(sampledAt, undefined, false)
    expect(oldServer.data.data.display_logs).not.toHaveProperty(
      'last_successful_page_read_duration_ms'
    )
    const get = vi
      .spyOn(api, 'get')
      .mockResolvedValueOnce(payload(null, 42))
      .mockResolvedValueOnce(payload(sampledAt, 0))
      .mockResolvedValueOnce(payload(sampledAt, 42))
      .mockResolvedValueOnce(payload(null, null))
      .mockResolvedValueOnce(oldServer)
    queryPage()
    await screen.findByRole('heading', { name: 'Usage log storage' })
    const label = 'Last observed successful read for the admin logs page'
    const durationLabel = 'Last successful log page query duration'
    expectFact(label, 'Unknown')
    expectFact(durationLabel, 'Unknown')
    expectFact('Last observed failed read for the admin logs page', 'Unknown')
    const refresh = () =>
      fireEvent.click(screen.getByRole('button', { name: 'Refresh status' }))
    const shownTime = () => screen.getByText(label).nextElementSibling
    refresh()
    await waitFor(() => expectFact(durationLabel, '<1 ms'))
    refresh()
    await waitFor(() => {
      expect(shownTime()?.firstElementChild).toHaveAttribute(
        'datetime',
        sampledAt
      )
      expectFact(durationLabel, '42 ms')
    })
    refresh()
    await waitFor(() => {
      expectFact(label, 'Unknown')
      expectFact(durationLabel, 'Unknown')
      expect(shownTime()?.firstElementChild).toBeNull()
    })
    refresh()
    await waitFor(() => expect(get).toHaveBeenCalledTimes(5))
    await waitFor(() => {
      expect(
        screen.getByRole('button', { name: 'Refresh status' })
      ).toBeEnabled()
      expectFact(label, 'Unknown')
      expectFact(durationLabel, 'Unknown')
      expect(shownTime()?.firstElementChild).toBeNull()
    })
    expect(get.mock.calls.map(([url]) => url)).toEqual(Array(5).fill(endpoint))
    expectFact('Log connection status', 'Unknown')
    expectFact('Last log connection check', 'Unknown')
    expectFact('Export worker status', 'Unknown')
    expectFact('Last successful export', 'Unknown')
    expectFact('Reconciliation status', 'Unknown')
  })

  it.each([
    ['failure after success', sampledAt, '2026-12-10T08:00:01Z'],
    ['success after failure', '2026-12-10T08:00:01Z', sampledAt],
    ['same completion time', sampledAt, sampledAt],
  ])(
    'shows read history without a current-health verdict: %s',
    async (_, successAt, failureAt) => {
      vi.spyOn(api, 'get').mockResolvedValue({
        data: {
          success: true,
          data: {
            sampled_at: null,
            display_logs: {
              backend: 'clickhouse',
              connection_state: 'unknown',
              last_successful_page_read_at: successAt,
              last_failed_page_read_at: failureAt,
              successful_page_read_remaining_ms: 60_000,
              failed_page_read_remaining_ms: 60_000,
              last_error: 'SYNTHETIC-PRIVATE-QUERY-ERROR',
            },
          },
        },
      })
      queryPage()
      await screen.findByRole('heading', { name: 'Usage log storage' })
      for (const [label, at] of [
        ['Last observed successful read for the admin logs page', successAt],
        ['Last observed failed read for the admin logs page', failureAt],
      ]) {
        expect(
          screen.getByText(label).nextElementSibling?.firstElementChild
        ).toHaveAttribute('datetime', at)
      }
      expect(
        screen.getByText(
          'Read timestamps cover recent history on this node, not current connectivity. Read timeouts are included; cancellations are not.'
        )
      ).toBeVisible()
      expectFact('Log connection status', 'Unknown')
      expectFact('Export worker status', 'Unknown')
      expectFact('Last successful export', 'Unknown')
      expectFact('Reconciliation status', 'Unknown')
      expect(screen.queryByText('SYNTHETIC-PRIVATE-QUERY-ERROR')).toBeNull()
    }
  )

  it.each(['not_run', 'unknown', 'checked'])(
    'ignores unobserved reconciliation status and time for %s',
    async (state) => {
      vi.spyOn(api, 'get').mockResolvedValue({
        data: {
          success: true,
          data: {
            analytics_export: { pg_producer_enabled: false },
            reconciliation: { state, last_checked_at: sampledAt },
          },
        },
      })
      queryPage()
      await screen.findByRole('heading', { name: 'Billing analytics export' })
      expect(screen.getByText(exportScope)).toBeVisible()
      expectFact('PostgreSQL billing event producer', 'Disabled')
      expectFact('Pending exports', 'Unknown')
      expectFact('Reconciliation status', 'Unknown')
      expectFact('Last reconciliation check', 'Unknown')
      expect(
        screen.getByText('Last reconciliation check').nextElementSibling
          ?.firstElementChild
      ).toBeNull()
    }
  )

  it.each([
    { logs: { backend: 'postgres', separate_database: false }, flag: 'No' },
    { logs: { backend: 'postgres', separate_database: true }, flag: 'Yes' },
    { logs: { backend: 'postgresql' }, flag: 'Unknown' },
  ])('scopes ClickHouse: $logs.backend / $flag', async ({ logs, flag }) => {
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: {
          display_logs: {
            ...logs,
            connection_state: 'not_configured',
            last_successful_page_read_at: sampledAt,
            last_successful_page_read_duration_ms: 42,
          },
          analytics_export: {},
        },
      },
    })
    queryPage()
    await screen.findByRole('heading', { name: 'Usage log storage' })
    expectFact('Log database', 'PostgreSQL')
    expectFact('Separate log connection', flag)
    expectFact('Log connection status', 'ClickHouse log storage not configured')
    expectFact('Last log connection check', 'Unknown')
    for (const label of [
      'Last observed successful read for the admin logs page',
      'Last successful log page query duration',
    ]) {
      expect(screen.queryByText(label, { selector: 'dt' })).toBeNull()
    }
    expectFact('Configured retention (days)', 'Unknown')
    expect(screen.getByText(exportScope)).toBeVisible()
    expectFact('PostgreSQL billing event producer', 'Unknown')
    expectFact('Pending exports', 'Unknown')
    expectFact('Reconciliation status', 'Unknown')
    fireEvent.click(screen.getByRole('button', { name: 'Refresh status' }))
    await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
    expect(get.mock.calls.map(([url]) => url)).toEqual([endpoint, endpoint])
  })

  it('does not revive evidence after a failed manual refresh', async () => {
    const valid = {
      success: true,
      data: {
        display_logs: {
          backend: 'clickhouse',
          last_successful_page_read_at: sampledAt,
          successful_page_read_remaining_ms: 60_000,
        },
      },
    }
    const get = vi
      .spyOn(api, 'get')
      .mockResolvedValueOnce({ data: valid })
      .mockResolvedValueOnce({ data: { success: false } })
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            display_logs: {
              backend: 'clickhouse',
              last_successful_page_read_at: sampledAt,
              successful_page_read_remaining_ms: 0,
            },
          },
        },
      })
    queryPage()
    await screen.findByRole('heading', { name: 'Usage log storage' })
    const label = 'Last observed successful read for the admin logs page'
    expect(
      screen.getByText(label).nextElementSibling?.firstElementChild
    ).toHaveAttribute('datetime', sampledAt)
    fireEvent.click(screen.getByRole('button', { name: 'Refresh status' }))
    await screen.findByRole('alert')
    expect(screen.queryByText(label)).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await screen.findByRole('heading', { name: 'Usage log storage' })
    expectFact(label, 'Unknown')
    expect(get).toHaveBeenCalledTimes(3)
  })

  it('keeps failed envelope details off the page and provides retry', async () => {
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: false, message: 'postgres://synthetic@storage.invalid' },
    })
    queryPage()
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Failed to load ClickHouse status')
    expect(alert).not.toHaveTextContent('postgres://synthetic@storage.invalid')
    expect(
      screen.queryByRole('heading', { name: 'Usage log storage' })
    ).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
  })
})
