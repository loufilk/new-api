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
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { api } from '@/lib/api'
import type { Row } from '@/lib/console-table'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import type { TaskPluginOption } from '../../api'
import { channelSchema, type Channel } from '../../types'
import { ChannelRowActionsLayoutContext } from '../channel-row-actions-context'
import { ChannelsProvider, useChannels } from '../channels-provider'
import { DataTableRowActions } from '../data-table-row-actions'

const originalAuth = useAuthStore.getState().auth
const pluginOptions: TaskPluginOption[] = [
  { key: 'with-balance', name: 'With balance', models: [], balance: true },
  { key: 'no-balance', name: 'No balance', models: [], balance: false },
]

beforeEach(() => {
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: { id: 1, username: 'root', role: ROLE.SUPER_ADMIN },
    },
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/task_plugin_options') {
      return { data: { success: true, data: pluginOptions } }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
})

afterEach(() => {
  cleanup()
  useAuthStore.setState({ auth: originalAuth })
  vi.restoreAllMocks()
})

test.each([
  { name: 'a built-in channel', type: 1, plugin: '', shown: true },
  {
    name: 'a plugin that reports one',
    type: 61,
    plugin: 'with-balance',
    shown: true,
  },
  {
    name: 'a plugin that does not',
    type: 61,
    plugin: 'no-balance',
    shown: false,
  },
  {
    // Without the bind permission the plugin is unknown; the server answers.
    name: 'a plugin, to an admin who cannot read plugins',
    type: 61,
    plugin: 'no-balance',
    admin: true,
    shown: true,
  },
])(
  '"Query Balance" follows whether $name can report a balance',
  async (item: {
    type: number
    plugin: string
    shown: boolean
    admin?: boolean
  }) => {
    if (item.admin) {
      useAuthStore.setState({
        auth: {
          ...originalAuth,
          user: { id: 2, username: 'admin', role: ROLE.ADMIN },
        },
      })
    }
    const channel: Channel = channelSchema.parse({
      id: 3,
      name: 'Channel',
      type: item.type,
      key: '',
      status: 1,
      created_time: 1,
      test_time: 0,
      response_time: 0,
      balance_updated_time: 0,
      setting: item.plugin
        ? JSON.stringify({ task_plugin_key: item.plugin })
        : '',
    })
    const user = userEvent.setup()
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ChannelsProvider>
          <TooltipProvider>
            <DataTableRowActions row={{ original: channel } as Row<Channel>} />
          </TooltipProvider>
        </ChannelsProvider>
      </QueryClientProvider>
    )
    if (item.plugin && !item.admin) {
      await vi.waitFor(() =>
        expect(api.get).toHaveBeenCalledWith('/api/task_plugin_options')
      )
    }

    await user.click(screen.getByRole('button', { name: 'Open menu' }))
    expect(
      await screen.findByRole('menuitem', { name: 'Test Connection' })
    ).toBeVisible()
    if (item.shown) {
      expect(
        await screen.findByRole('menuitem', { name: 'Query Balance' })
      ).toBeVisible()
    } else {
      expect(
        screen.queryByRole('menuitem', { name: 'Query Balance' })
      ).not.toBeInTheDocument()
    }
    if (item.admin) {
      expect(api.get).not.toHaveBeenCalledWith('/api/task_plugin_options')
    }
  }
)

test.each([
  { base_url: 'https://ark.cn-beijing.volces.com', available: true },
  { base_url: 'doubao-coding-plan', available: false },
])(
  'VolcEngine row menu exposes discovery only for a supported saved endpoint $base_url',
  async ({ base_url, available }) => {
    const channel = channelSchema.parse({
      id: 3,
      name: 'VolcEngine',
      type: 45,
      base_url,
      key: '',
      status: 1,
      created_time: 1,
      test_time: 0,
      response_time: 0,
      balance_updated_time: 0,
    })
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const user = userEvent.setup()
    const view = render(
      <QueryClientProvider client={client}>
        <ChannelsProvider>
          <TooltipProvider>
            <DataTableRowActions row={{ original: channel } as Row<Channel>} />
          </TooltipProvider>
        </ChannelsProvider>
      </QueryClientProvider>
    )
    await user.click(screen.getByRole('button', { name: 'Open menu' }))
    await screen.findByRole('menuitem', { name: 'Test Connection' })
    for (const name of ['Fetch Models', 'Upstream Updates']) {
      const item = screen.queryByRole('menuitem', { name })
      if (available) expect(item).toBeVisible()
      else expect(item).not.toBeInTheDocument()
    }
    expect(api.get).not.toHaveBeenCalled()
    view.unmount()
    client.clear()
  }
)

function DialogState() {
  const { open, currentRow } = useChannels()
  return (
    <output data-testid='channel-dialog'>
      {open}:{currentRow?.id}
    </output>
  )
}

test.each([
  { layout: 'table', status: 1, operate: false, write: false, root: false },
  { layout: 'card', status: 2, operate: false, write: false, root: false },
  { layout: 'card', status: 1, operate: false, write: true, root: false },
  { layout: 'table', status: 2, operate: true, write: false, root: false },
  { layout: 'card', status: 1, operate: true, write: false, root: false },
  { layout: 'card', status: 3, operate: false, write: false, root: true },
] as const)(
  '$layout row actions: status=$status, operate=$operate, write=$write, root=$root',
  async ({ layout, status, operate, write, root }) => {
    const allowed = root || operate
    if (!root) {
      useAuthStore.setState({
        auth: {
          ...originalAuth,
          user: {
            id: 2,
            username: 'admin',
            role: ROLE.ADMIN,
            permissions: {
              admin_permissions: { channel: { read: true, operate, write } },
            },
          },
        },
      })
    }
    const get = vi
      .spyOn(api, 'get')
      .mockResolvedValue({ data: { success: true, time: 0.4 } })
    const post = vi
      .spyOn(api, 'post')
      .mockResolvedValue({ data: { success: true } })
    const user = userEvent.setup()
    const channel = channelSchema.parse({
      id: 3,
      name: 'Channel',
      type: 1,
      key: '',
      status,
      created_time: 1,
      test_time: 0,
      response_time: 0,
      balance_updated_time: 0,
    })
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ChannelsProvider>
          <TooltipProvider>
            <ChannelRowActionsLayoutContext.Provider value={layout}>
              <DataTableRowActions
                row={{ original: channel } as Row<Channel>}
              />
            </ChannelRowActionsLayoutContext.Provider>
          </TooltipProvider>
          <DialogState />
        </ChannelsProvider>
      </QueryClientProvider>
    )
    const reason = 'No permission to perform this action'
    const actions = ['Test Connection', status === 1 ? 'Disable' : 'Enable']
    if (layout === 'card') actions.push('Test Channel Connection')
    for (const label of actions) {
      const name = allowed ? label : `${label}: ${reason}`
      const button = screen.getByRole('button', { name })
      if (!allowed) expect(button).toHaveAttribute('aria-disabled', 'true')
      await user.click(button)
      if (!allowed) {
        expect(button).toHaveFocus()
        await user.keyboard('{Enter}[Space]')
      }
    }
    expect(get).toHaveBeenCalledTimes(allowed ? 1 : 0)
    expect(post).toHaveBeenCalledTimes(allowed ? 1 : 0)
    if (allowed) {
      expect(get).toHaveBeenCalledWith('/api/channel/test/3', expect.anything())
      expect(post).toHaveBeenCalledWith(
        '/api/channel/3/status',
        { status: status === 1 ? 2 : 1 },
        expect.anything()
      )
    }
    const selected = screen.getByTestId('channel-dialog')
    expect(selected).toHaveTextContent(
      allowed && layout === 'card' ? /^test-channel:3$/ : /^:$/
    )
    await user.click(screen.getByRole('button', { name: 'Open menu' }))
    const item = await screen.findByRole('menuitem', {
      name: 'Test Connection',
    })
    if (allowed) {
      await user.click(item)
      expect(selected).toHaveTextContent(/^test-channel:3$/)
    } else {
      expect(item).toHaveAttribute('aria-disabled', 'true')
      expect(item).toHaveAttribute('aria-description', reason)
    }
  }
)
