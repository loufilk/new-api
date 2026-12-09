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
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { afterEach, expect, test, vi } from 'vitest'

import * as api from '../api'
import { CreateDeploymentDrawer } from '../components/dialogs/create-deployment-drawer'
import { UpdateConfigDialog } from '../components/dialogs/update-config-dialog'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

test.each(['create', 'update'] as const)(
  '%s sends container fields to their deployment API keys',
  async (mode) => {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const create = vi
      .spyOn(api, 'createDeployment')
      .mockResolvedValue({ success: true })
    const update = vi
      .spyOn(api, 'updateDeployment')
      .mockResolvedValue({ success: true })
    vi.spyOn(api, 'getHardwareTypes').mockResolvedValue({
      success: true,
      data: { hardware_types: [{ id: 3, name: 'Test GPU', max_gpus: 1 }] },
    })
    vi.spyOn(api, 'getAvailableReplicas').mockResolvedValue({
      success: true,
      data: { replicas: [{ location_id: 7, location_name: 'Test region' }] },
    })
    vi.spyOn(api, 'estimatePrice').mockResolvedValue({ success: true })
    vi.spyOn(api, 'checkClusterNameAvailability').mockResolvedValue({
      success: true,
      data: { available: true },
    })
    vi.spyOn(api, 'getDeployment').mockResolvedValue({
      success: true,
      data: {
        container_config: {
          image_url: 'example/image',
          entrypoint: ['existing', 'cmd'],
          traffic_port: 8000,
        },
      },
    })
    render(
      <QueryClientProvider client={client}>
        {mode === 'create' ? (
          <CreateDeploymentDrawer open onOpenChange={vi.fn()} />
        ) : (
          <UpdateConfigDialog open deploymentId={12} onOpenChange={vi.fn()} />
        )}
      </QueryClientProvider>
    )
    const user = userEvent.setup()
    if (mode === 'create') {
      fireEvent.change(screen.getByLabelText('Container name'), {
        target: { value: 'example' },
      })
      await user.click(screen.getByRole('combobox', { name: 'Hardware type' }))
      await user.click(await screen.findByRole('option', { name: 'Test GPU' }))
      await user.click(await screen.findByPlaceholderText('Select locations'))
      await user.click(
        await screen.findByRole('option', { name: 'Test region' })
      )
      await user.keyboard('{Escape}')
    } else {
      await screen.findByDisplayValue('existing cmd')
      await user.click(
        screen.getByRole('button', { name: 'Registry (optional)' })
      )
      await user.click(
        screen.getByRole('button', { name: 'Environment variables' })
      )
    }
    const secret = screen.getByLabelText('Registry secret')
    expect(secret).toHaveAttribute('type', 'password')
    const edit = (element: HTMLElement, value: string) =>
      fireEvent.input(element, { target: { value } })
    edit(secret, 'registry-test-value')
    edit(screen.getByLabelText('Registry username'), 'registry-user')
    edit(screen.getByLabelText('Entrypoint (space separated)'), 'bash -lc')
    edit(screen.getByLabelText('Args (space separated)'), 'one  two')
    edit(screen.getByPlaceholderText('{"KEY":"VALUE"}'), '{"PORT":8000}')
    const submit = screen.getByRole('button', {
      name: mode === 'create' ? 'Create' : 'Update',
    })
    const feedback = vi.spyOn(toast, 'error')
    const secretEnv = screen.getByPlaceholderText('{"SECRET":"VALUE"}')
    for (const [input, message] of [
      ['[]', 'JSON must be an object'],
      ['{invalid-test-value', 'Invalid JSON format'],
    ]) {
      edit(secretEnv, input)
      await user.click(submit)
      await waitFor(() => expect(feedback).toHaveBeenLastCalledWith(message))
      expect(create).not.toHaveBeenCalled()
      expect(update).not.toHaveBeenCalled()
    }
    edit(secretEnv, '{"TOKEN":"env-test-value"}')
    await user.click(submit)
    const runtime = {
      entrypoint: ['bash', '-lc'],
      args: ['one', 'two'],
      env_variables: { PORT: '8000' },
      secret_env_variables: { TOKEN: 'env-test-value' },
    }
    const registry = {
      registry_username: 'registry-user',
      registry_secret: 'registry-test-value',
    }
    if (mode === 'create') {
      await waitFor(() =>
        expect(create).toHaveBeenCalledWith(
          expect.objectContaining({
            container_config: expect.objectContaining(runtime),
            registry_config: expect.objectContaining(registry),
          })
        )
      )
    } else {
      await waitFor(() =>
        expect(update).toHaveBeenCalledWith(
          12,
          expect.objectContaining({ ...runtime, ...registry })
        )
      )
    }
  }
)
