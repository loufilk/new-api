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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ComponentProps, ReactNode } from 'react'
import { afterEach, expect, test } from 'vitest'

import { DashboardSection } from '../dashboard-section'

const clients: QueryClient[] = []

function renderDashboard(
  defaultValues: ComponentProps<typeof DashboardSection>['defaultValues']
) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: 0 },
      mutations: { retry: false },
    },
  })
  clients.push(client)
  return render(<DashboardSection defaultValues={defaultValues} />, {
    wrapper: (props: { children: ReactNode }) => (
      <QueryClientProvider client={client}>
        {props.children}
      </QueryClientProvider>
    ),
  })
}

afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
})

test('toggling the dashboard enables and disables its refresh and granularity controls', async () => {
  const user = userEvent.setup()
  renderDashboard({
    DataExportEnabled: false,
    DataExportInterval: 5,
    DataExportDefaultTime: 'hour',
  })
  const toggle = screen.getByRole('switch', { name: 'Enable Data Dashboard' })
  const interval = screen.getByRole('spinbutton', {
    name: 'Refresh interval (minutes)',
  })
  const granularity = screen.getByRole('combobox', {
    name: 'Default time granularity',
  })
  expect(toggle).not.toBeChecked()
  expect(interval).toBeDisabled()
  expect(granularity).toBeDisabled()

  await user.click(toggle)
  expect(toggle).toBeChecked()
  expect(interval).toBeEnabled()
  expect(granularity).toBeEnabled()

  await user.click(toggle)
  expect(toggle).not.toBeChecked()
  expect(interval).toBeDisabled()
  expect(granularity).toBeDisabled()
})

test('refreshed default values replace the draft and restore the matching enabled controls', async () => {
  const user = userEvent.setup()
  const view = renderDashboard({
    DataExportEnabled: true,
    DataExportInterval: 5,
    DataExportDefaultTime: 'hour',
  })
  const interval = screen.getByRole('spinbutton', {
    name: 'Refresh interval (minutes)',
  })
  await user.clear(interval)
  await user.type(interval, '30')
  await user.click(
    screen.getByRole('switch', { name: 'Enable Data Dashboard' })
  )
  expect(interval).toBeDisabled()

  view.rerender(
    <DashboardSection
      defaultValues={{
        DataExportEnabled: true,
        DataExportInterval: 15,
        DataExportDefaultTime: 'week',
      }}
    />
  )

  await waitFor(() => {
    expect(
      screen.getByRole('switch', { name: 'Enable Data Dashboard' })
    ).toBeChecked()
    expect(interval).toBeEnabled()
    expect(interval).toHaveValue(15)
    const granularity = screen.getByRole('combobox', {
      name: 'Default time granularity',
    })
    expect(granularity).toBeEnabled()
    expect(granularity).toHaveTextContent('Week')
  })
})
