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
import { render, screen, within } from '@testing-library/react'
import { type ReactNode } from 'react'
import { describe, expect, it, vi } from 'vitest'

import {
  getDeployment,
  getDeploymentLogs,
  listDeploymentContainers,
} from '../../api'
import { ViewDetailsDialog } from './view-details-dialog'
import { ViewLogsDialog } from './view-logs-dialog'

vi.mock('../../api', () => ({
  getDeployment: vi.fn(),
  getDeploymentLogs: vi.fn(),
  listDeploymentContainers: vi.fn(),
}))

function renderDialog(dialog: ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: Infinity } },
  })
  return render(
    <QueryClientProvider client={client}>{dialog}</QueryClientProvider>
  )
}

describe('deployment detail and log summaries', () => {
  it('keeps the metric labels, value fallbacks, and card order', async () => {
    vi.mocked(getDeployment).mockResolvedValue({
      success: true,
      data: {
        status: 'Running',
        brand_name: 'NVIDIA',
        hardware_name: 'A100',
        hardware_qty: 2,
      },
    })
    vi.mocked(listDeploymentContainers).mockResolvedValue({
      success: true,
      data: { containers: [{ container_id: 'one' }, { container_id: 'two' }] },
    })

    renderDialog(
      <ViewDetailsDialog open deploymentId={1} onOpenChange={vi.fn()} />
    )

    const dialog = within(
      await screen.findByRole('dialog', { name: 'Deployment details' })
    )
    const label = await dialog.findByText('Total GPUs')
    const grid = label.parentElement?.parentElement
    const metrics = Array.from(grid?.children ?? [], (card) => card.textContent)
    expect(metrics).toEqual([
      'StatusRunning',
      'HardwareNVIDIA A100',
      'Total GPUs2',
      'Containers2',
    ])
  })

  it('keeps duplicate lines, newline normalization, and trailing blank lines', async () => {
    vi.mocked(listDeploymentContainers).mockResolvedValue({
      success: true,
      data: { containers: [{ container_id: 'one' }] },
    })
    vi.mocked(getDeploymentLogs).mockResolvedValue({
      success: true,
      data: 'repeat\r\nmiddle\rrepeat\n',
    })

    renderDialog(<ViewLogsDialog open deploymentId={2} onOpenChange={vi.fn()} />)

    const dialog = within(
      await screen.findByRole('dialog', { name: 'Deployment logs' })
    )
    const line = await dialog.findByText('middle')
    const lines = Array.from(
      line.parentElement?.children ?? [],
      (row) => row.textContent
    )
    expect(lines).toEqual([
      'repeat',
      'middle',
      'repeat',
      '',
    ])
    expect(getDeploymentLogs).toHaveBeenCalledWith(2, {
      container_id: 'one',
      stream: 'stdout',
      limit: 500,
    })
    expect(dialog.getByRole('button', { name: 'Download' })).toBeEnabled()
  })

  it.each([
    { ids: [], text: 'No containers', fetchesLogs: false },
    { ids: [''], text: 'Please select a container', fetchesLogs: false },
    { ids: ['one'], text: 'No logs', fetchesLogs: true },
  ])('keeps the "$text" state distinct', async ({ ids, text, fetchesLogs }) => {
    vi.mocked(listDeploymentContainers).mockResolvedValue({
      success: true,
      data: { containers: ids.map((id) => ({ container_id: id })) },
    })
    vi.mocked(getDeploymentLogs).mockResolvedValue({
      success: true,
      data: ' \r\n ',
    })

    renderDialog(<ViewLogsDialog open deploymentId={3} onOpenChange={vi.fn()} />)

    const dialog = within(
      await screen.findByRole('dialog', { name: 'Deployment logs' })
    )
    expect(await dialog.findByText(text, { selector: 'div.py-8' })).toBeVisible()
    expect(dialog.getByRole('button', { name: 'Download' })).toBeDisabled()
    expect(getDeploymentLogs).toHaveBeenCalledTimes(fetchesLogs ? 1 : 0)
  })
})
