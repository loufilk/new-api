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
import { useState, type ComponentProps, type ReactNode } from 'react'
import { describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { MonitoringSettingsSection } from '../../integrations/monitoring-settings-section'
import { PerformanceSection } from '../performance-section'

const monitoringDefaults: ComponentProps<
  typeof MonitoringSettingsSection
>['defaultValues'] = {
  'perf_metrics_setting.enabled': true,
  'perf_metrics_setting.flush_interval': 5,
  'perf_metrics_setting.bucket_time': 'hour',
  'perf_metrics_setting.retention_days': 30,
}

const performanceDefaults: ComponentProps<
  typeof PerformanceSection
>['defaultValues'] = {
  'performance_setting.disk_cache_enabled': true,
  'performance_setting.disk_cache_threshold_mb': 8,
  'performance_setting.disk_cache_max_size_mb': 100,
  'performance_setting.disk_cache_path': '',
  'performance_setting.monitor_enabled': false,
  'performance_setting.monitor_cpu_threshold': 90,
  'performance_setting.monitor_memory_threshold': 80,
  'performance_setting.monitor_disk_threshold': 95,
}

function ActionsFixture({ children }: { children: ReactNode }) {
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  return (
    <SettingsPageProvider actionsContainer={actions}>
      <div ref={setActions} />
      {children}
    </SettingsPageProvider>
  )
}

function mountForm(form: ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  function tree(children: ReactNode) {
    return (
      <QueryClientProvider client={client}>
        <ActionsFixture>{children}</ActionsFixture>
      </QueryClientProvider>
    )
  }
  const { rerender } = render(tree(form))
  return (next: ReactNode) => rerender(tree(next))
}

function field(name: string) {
  return screen.getByRole('spinbutton', { name })
}

function save() {
  fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))
}

describe('operations settings form contracts', () => {
  it('retains metric drafts, adopts untouched defaults, and sends only the changed option', async () => {
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const rerender = mountForm(
      <MonitoringSettingsSection defaultValues={monitoringDefaults} />
    )
    const flush = field('Flush interval (minutes)')
    fireEvent.change(flush, { target: { value: '7' } })
    rerender(
      <MonitoringSettingsSection
        defaultValues={{
          ...monitoringDefaults,
          'perf_metrics_setting.flush_interval': 6,
          'perf_metrics_setting.retention_days': 12,
        }}
      />
    )

    await waitFor(() => expect(field('Retention days')).toHaveValue(12))
    expect(flush).toHaveValue(7)
    save()
    await waitFor(() =>
      expect(put).toHaveBeenCalledExactlyOnceWith('/api/option/', {
        key: 'perf_metrics_setting.flush_interval',
        value: 7,
      })
    )
  })

  it('keeps the cache directory labeled and clears a saved path', async () => {
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: { config: { is_running_in_container: false } },
      },
    })
    mountForm(
      <PerformanceSection
        defaultValues={{
          ...performanceDefaults,
          'performance_setting.disk_cache_path': '/tmp/test-disk-cache',
        }}
      />
    )

    const directory = screen.getByRole('textbox', { name: 'Cache Directory' })
    expect(directory).toHaveAttribute(
      'name',
      'performance_setting.disk_cache_path'
    )
    expect(directory.closest('[data-slot="form-item"]')).toHaveClass('max-w-md')
    expect(directory).toHaveValue('/tmp/test-disk-cache')
    const diskCache = screen.getByRole('switch', { name: 'Enable Disk Cache' })
    fireEvent.click(diskCache)
    expect(directory).toBeDisabled()
    fireEvent.click(diskCache)
    expect(directory).toBeEnabled()
    fireEvent.change(directory, { target: { value: '' } })
    fireEvent.blur(directory)
    save()
    await waitFor(() =>
      expect(put).toHaveBeenCalledExactlyOnceWith('/api/option/', {
        key: 'performance_setting.disk_cache_path',
        value: '',
      })
    )
  })

  it('keeps thresholds, help and ordered writes in the performance form', async () => {
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: {
          config: { is_running_in_container: true },
          disk_space_info: {
            free: 4 * 1024 ** 3,
            total: 8 * 1024 ** 3,
            used: 4 * 1024 ** 3,
            used_percent: 50,
          },
        },
      },
    })
    mountForm(<PerformanceSection defaultValues={performanceDefaults} />)

    const maxSize = field('Max Disk Cache Size (MB)')
    await screen.findByText('Free: 4 GB / Total: 8 GB')
    expect(
      screen.queryByRole('textbox', { name: 'Cache Directory' })
    ).not.toBeInTheDocument()
    expect(maxSize).toHaveAccessibleDescription('Free: 4 GB / Total: 8 GB')
    expect(maxSize).toHaveAttribute('min', '100')
    const cpu = field('CPU Threshold (%)')
    const memory = field('Memory Threshold (%)')
    const disk = field('Disk Threshold (%)')
    expect(cpu).toBeDisabled()
    expect(memory).toHaveAttribute('max', '100')
    expect(disk).toHaveAttribute('max', '100')
    expect(cpu).not.toHaveAttribute('max')
    fireEvent.click(
      screen.getByRole('switch', { name: 'Enable Performance Monitoring' })
    )
    expect(cpu).toBeEnabled()
    fireEvent.change(cpu, { target: { value: '101' } })
    fireEvent.change(memory, { target: { value: '101' } })
    save()
    await waitFor(() => expect(memory).toHaveAttribute('aria-invalid', 'true'))
    expect(put).not.toHaveBeenCalled()

    fireEvent.change(memory, { target: { value: '100' } })
    fireEvent.change(disk, { target: { value: '100' } })
    save()
    await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
    expect(put.mock.calls).toEqual([
      [
        '/api/option/',
        { key: 'performance_setting.monitor_enabled', value: true },
      ],
      [
        '/api/option/',
        { key: 'performance_setting.monitor_cpu_threshold', value: 101 },
      ],
      [
        '/api/option/',
        { key: 'performance_setting.monitor_memory_threshold', value: 100 },
      ],
      [
        '/api/option/',
        { key: 'performance_setting.monitor_disk_threshold', value: 100 },
      ],
    ])
    expect(get.mock.calls).toEqual([
      ['/api/performance/stats'],
      ['/api/performance/stats'],
    ])
  })
})
