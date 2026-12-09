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
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Toaster } from 'sonner'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import type { BillingModeStatus } from '../mode-api'
import { BillingModeControl } from '../mode-control'
import { billingModeFixture, disabledBillingModeFixture } from './mode-fixture'

const clients: QueryClient[] = []

function renderControl(status = billingModeFixture) {
  const response = { status: structuredClone(status), success: true }
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: 0 },
      mutations: { retry: false },
    },
  })
  clients.push(client)
  const get = vi.spyOn(api, 'get').mockImplementation(async () => ({
    data: {
      success: response.success,
      data: response.status,
      message: response.success ? '' : 'Mode status failed',
    },
  }))
  render(
    <QueryClientProvider client={client}>
      <BillingModeControl userId={7} />
      <Toaster />
    </QueryClientProvider>
  )
  return { response, client, get, user: userEvent.setup() }
}

afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
  vi.restoreAllMocks()
})

test('a keyboard-selected mode is confirmed with its original revision and stays pending until accounts and nodes acknowledge it', async () => {
  const { response, user } = renderControl()
  const put = vi.spyOn(api, 'put').mockImplementation(async () => {
    response.status = {
      ...response.status,
      target_mode: 'speed_first',
      revision: 5,
      state: 'pending',
      ready: false,
      can_switch: false,
      nodes_ready: false,
      accounts: {
        enrolled: 2,
        strict: 1,
        speed_first: 1,
        waiting: 1,
        blocked: 0,
        ready: false,
      },
    }
    return { data: { success: true, data: response.status } }
  })
  const speed = await screen.findByRole('button', { name: 'Speed-first mode' })
  speed.focus()
  await user.keyboard(' ')
  expect(speed).toHaveAttribute('aria-pressed', 'true')
  await user.click(screen.getByRole('button', { name: 'Change billing mode' }))
  expect(put).not.toHaveBeenCalled()
  const dialog = await screen.findByRole('alertdialog', {
    name: 'Confirm billing mode change',
  })
  await user.click(
    within(dialog).getByRole('button', { name: 'Request mode change' })
  )
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/billing/speed/mode',
      { target_mode: 'speed_first', expected_revision: 4 },
      expect.objectContaining({ skipAuthRefresh: true })
    )
  )
  expect(
    await screen.findByText('Billing mode transition pending')
  ).toBeVisible()
  expect(screen.queryByText('Billing mode applied')).not.toBeInTheDocument()
  expect(screen.getByText('Billing mode change requested.')).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Change billing mode' })
  ).toBeDisabled()
  response.status = {
    ...response.status,
    state: 'ready',
    ready: true,
    can_switch: true,
    nodes_ready: true,
    local: {
      ...response.status.local,
      target_mode: 'speed_first',
      control_revision: 5,
    },
    nodes: [
      {
        ...response.status.nodes[0],
        applied_mode: 'speed_first',
        applied_revision: 5,
      },
    ],
    accounts: {
      enrolled: 2,
      strict: 0,
      speed_first: 2,
      waiting: 0,
      blocked: 0,
      ready: true,
    },
  }
  await user.click(screen.getByRole('button', { name: 'Refresh mode status' }))
  expect(await screen.findByText('Billing mode applied')).toBeVisible()
})

test('an old node without explicit capability blocks mode selection and explains the missing acknowledgment', async () => {
  const status: BillingModeStatus = {
    ...billingModeFixture,
    state: 'blocked',
    ready: false,
    can_switch: false,
    nodes_ready: false,
    reason:
      'Billing mode switching requires ready gateways and workers on every active node.',
    nodes: [
      {
        ...billingModeFixture.nodes[0],
        node_name: 'old-gateway',
        capable: false,
        runtime_ready: false,
        ready: false,
        process_role: '',
        applied_mode: '',
        applied_revision: 0,
        reason: 'Node has not reported billing mode capability.',
      },
    ],
  }
  renderControl(status)
  expect(
    await screen.findByRole('button', { name: 'Speed-first mode' })
  ).toBeDisabled()
  expect(
    screen.getByRole('button', { name: 'Change billing mode' })
  ).toBeDisabled()
  expect(
    screen.getByText('Node has not reported billing mode capability.')
  ).toBeVisible()
  expect(screen.getByText('old-gateway')).toBeVisible()
})

test('a stale revision reports the server conflict and reloads without a success message or automatic resubmission', async () => {
  const { response, user } = renderControl()
  const put = vi.spyOn(api, 'put').mockImplementation(async () => {
    response.status = { ...response.status, revision: 5 }
    return {
      data: {
        success: false,
        message: 'Billing mode changed; refresh and try again.',
        message_key: 'Billing mode changed; refresh and try again.',
      },
    }
  })
  await user.click(
    await screen.findByRole('button', { name: 'Speed-first mode' })
  )
  await user.click(screen.getByRole('button', { name: 'Change billing mode' }))
  await user.click(
    within(await screen.findByRole('alertdialog')).getByRole('button', {
      name: 'Request mode change',
    })
  )
  expect(
    await screen.findByText('Billing mode changed; refresh and try again.')
  ).toBeVisible()
  expect(await screen.findByText('Configuration revision: 5')).toBeVisible()
  expect(
    screen.queryByText('Billing mode change requested.')
  ).not.toBeInTheDocument()
  expect(put).toHaveBeenCalledTimes(1)
})

test('a deployment without hot-switch capability remains readable and disables mode changes', async () => {
  renderControl(disabledBillingModeFixture)
  expect(
    await screen.findByText('Billing mode switching unavailable')
  ).toBeVisible()
  expect(screen.getByRole('button', { name: 'Strict mode' })).toBeDisabled()
  expect(
    screen.getByText('Billing mode switching is not enabled on this node.')
  ).toBeVisible()
})

test('fixed speed-first billing shows all-account coverage instead of historical transition controls and clears the status after a failed refresh', async () => {
  const { response, user } = renderControl({
    ...disabledBillingModeFixture,
    target_mode: 'speed_first',
    accounts: billingModeFixture.accounts,
    nodes: billingModeFixture.nodes,
  })
  expect(await screen.findByText('Global speed-first mode')).toBeVisible()
  expect(
    screen.getByText(
      'All accounts use speed-first billing for new requests, including the first request from a new account.'
    )
  ).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Strict mode' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Change billing mode' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByText('Billing mode switching unavailable')
  ).not.toBeInTheDocument()
  expect(screen.queryByText('gateway-east')).not.toBeInTheDocument()
  expect(screen.queryByRole('table')).not.toBeInTheDocument()

  response.success = false
  await user.click(screen.getByRole('button', { name: 'Refresh mode status' }))
  expect(await screen.findByText('Failed to load billing mode')).toBeVisible()
  expect(screen.queryByText('Global speed-first mode')).not.toBeInTheDocument()
})

test('an account needing reconciliation keeps its displayed mode while the administrator can change the target for other accounts', async () => {
  const status: BillingModeStatus = {
    ...billingModeFixture,
    target_mode: 'speed_first',
    state: 'blocked',
    ready: false,
    accounts: {
      enrolled: 2,
      strict: 1,
      speed_first: 1,
      waiting: 1,
      blocked: 1,
      ready: false,
      reason: 'account_reconciliation_required',
      reasons: { request_outcome_unknown: 1 },
      accounts: [
        {
          user_id: 42,
          effective_mode: 'strict',
          target_mode: 'speed_first',
          phase: 'blocked',
          blocker: 'request_outcome_unknown',
          active_requests: 0,
          pending_events: 0,
          unknown_requests: 1,
        },
      ],
    },
  }
  const { user } = renderControl(status)
  const put = vi.spyOn(api, 'put').mockResolvedValue({
    data: {
      success: true,
      data: { ...status, target_mode: 'strict', revision: 5 },
    },
  })
  await screen.findByText('Accounts awaiting a mode change')
  const row = screen.getByRole('row', {
    name: /42 Strict mode Speed-first mode/,
  })
  expect(within(row).getByText('Strict mode')).toBeVisible()
  expect(within(row).getByText('Request outcome needs review')).toBeVisible()
  expect(
    within(row).getByText('0 running · 0 awaiting settlement · 1 to review')
  ).toBeVisible()
  expect(
    screen.getByText(
      'Accounts needing reconciliation keep their current mode while other accounts can switch.'
    )
  ).toBeVisible()
  expect(screen.queryByText('Billing mode applied')).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Strict mode' }))
  await user.click(screen.getByRole('button', { name: 'Change billing mode' }))
  await user.click(
    within(await screen.findByRole('alertdialog')).getByRole('button', {
      name: 'Request mode change',
    })
  )
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/billing/speed/mode',
      { target_mode: 'strict', expected_revision: 4 },
      expect.any(Object)
    )
  )
})

test('a registered offline node remains a blocker and shows the required retirement action', async () => {
  const status: BillingModeStatus = {
    ...billingModeFixture,
    state: 'blocked',
    ready: false,
    can_switch: false,
    nodes_ready: false,
    nodes: [
      {
        ...billingModeFixture.nodes[0],
        online: false,
        ready: false,
        reason:
          'Offline node must reconnect or be retired after its process has stopped.',
      },
    ],
  }
  renderControl(status)
  expect(await screen.findByText('Offline')).toBeVisible()
  expect(
    screen.getByText(
      'Offline node must reconnect or be retired after its process has stopped.'
    )
  ).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Change billing mode' })
  ).toBeDisabled()
})

test('a failed status refresh removes mode actions until a successful retry', async () => {
  const { response, user } = renderControl()
  await screen.findByText('Billing mode applied')
  response.success = false
  await user.click(screen.getByRole('button', { name: 'Refresh mode status' }))
  expect(await screen.findByText('Failed to load billing mode')).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Change billing mode' })
  ).not.toBeInTheDocument()
})

test('retained strict bills remain visible after new request modes are applied', async () => {
  const status: BillingModeStatus = {
    ...billingModeFixture,
    target_mode: 'speed_first',
    retain_strict_responsibilities: true,
    accounts: {
      enrolled: 2,
      waiting: 0,
      blocked: 0,
      ready: true,
      strict: 0,
      speed_first: 2,
      retained_accounts: 1,
    },
  }
  const { response, user } = renderControl(status)
  expect(await screen.findByText('Billing mode applied')).toBeVisible()
  expect(
    screen.getByText('Old strict billing awaiting closure: 1 accounts')
  ).toBeVisible()
  response.status = {
    ...status,
    accounts: {
      ...status.accounts,
      enrolled: 2,
      strict: 0,
      speed_first: 2,
      waiting: 0,
      blocked: 0,
      ready: true,
      retained_accounts: 0,
    },
  }
  await user.click(screen.getByRole('button', { name: 'Refresh mode status' }))
  expect(
    await screen.findByText('Old strict billing awaiting closure: 0 accounts')
  ).toBeVisible()
  expect(screen.getByText('Billing mode applied')).toBeVisible()
})
