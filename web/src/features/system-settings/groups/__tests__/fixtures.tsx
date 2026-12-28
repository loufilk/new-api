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
import { render } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { onTestFinished, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { api } from '@/lib/api'

import { SettingsPageFixture } from '../../__tests__/settings-page-fixture'
import type { GroupAccountsData, GroupsData, GroupSettings } from '../api'

export function group(
  name: string,
  patch: Partial<GroupSettings> = {}
): GroupSettings {
  return {
    name,
    ratio: 1,
    topup_ratio: null,
    access: 'everyone',
    label: '',
    description: '',
    platform: '',
    icon: '',
    sort_order: 0,
    badges: [],
    ...patch,
  }
}

const noUsage = {
  users: 0,
  keys: 0,
  channels: 0,
  enabled_channels: 0,
  grants: 0,
  personal_rates: 0,
}

export function groupsData(patch: Partial<GroupsData> = {}): GroupsData {
  return {
    revision: 7,
    groups: [
      group('default'),
      group('gpt-main', { label: 'GPT main', ratio: 0.35 }),
      group('private', { label: 'Private line', access: 'granted' }),
    ],
    usage: {
      default: { ...noUsage, users: 3 },
      'gpt-main': { ...noUsage, channels: 2, enabled_channels: 1, keys: 12 },
      private: { ...noUsage, grants: 1 },
    },
    public_lines: {},
    ...patch,
  }
}

export const accountsData: GroupAccountsData = {
  accounts: [
    {
      user_id: 11,
      username: 'alice',
      display_name: '',
      group: 'default',
      grants: ['private'],
      rates: { 'gpt-main': 0.3 },
    },
  ],
  truncated: false,
  personal_rates_enabled: true,
}

/** Answers reads from `server`, so a test can change what the next read sees. */
export function serve(server: {
  groups: GroupsData
  accounts?: GroupAccountsData
  options?: { key: string; value: string }[]
  other?: object
}) {
  return vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/option/groups') {
      return { data: { success: true, data: server.groups } }
    }
    if (url === '/api/option/groups/accounts') {
      return { data: { success: true, data: server.accounts ?? accountsData } }
    }
    if (url === '/api/option/') {
      return { data: { success: true, data: server.options ?? [] } }
    }
    const other = (server.other ?? {}) as Record<string, unknown>
    if (url in other) return { data: { success: true, data: other[url] } }
    return { data: { success: true, data: { items: [], total: 0 } } }
  })
}

export const conflict = {
  isAxiosError: true,
  response: {
    status: 409,
    data: { success: false, message: 'Group settings changed' },
  },
}

export function renderSettings(ui: ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  onTestFinished(() => client.clear())
  const wrap = (children: ReactNode) => (
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <SettingsPageFixture>{children}</SettingsPageFixture>
      </TooltipProvider>
    </QueryClientProvider>
  )
  const view = render(wrap(ui))
  return {
    client,
    user: userEvent.setup(),
    rerender: (next: ReactNode) => view.rerender(wrap(next)),
  }
}
