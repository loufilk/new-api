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
import { useQuery, type QueryClient } from '@tanstack/react-query'

import type { groupCatalogBadges } from '@/features/pricing/lib/group-catalog-badges'
import { useAuthSessionEpoch } from '@/hooks/use-auth-session-epoch'
import { api } from '@/lib/api'
import {
  getServerErrorSources,
  getServerErrorStatus,
  requireServerSuccess,
} from '@/lib/server-error-message'

export type GroupAccess = 'everyone' | 'granted' | 'assigned'
export type GroupBadgeId = keyof typeof groupCatalogBadges

export type GroupSettings = {
  name: string
  ratio: number
  topup_ratio: number | null
  access: GroupAccess
  label: string
  description: string
  platform: string
  icon: string
  sort_order: number
  badges: GroupBadgeId[]
}

export type GroupUsage = {
  users: number
  keys: number
  channels: number
  enabled_channels: number
  grants: number
  personal_rates: number
}

export type PublicLine = {
  label: string
  sort_order?: number
  badges?: GroupBadgeId[]
  representative_model?: string
  publish_health?: boolean
}

export type GroupNoticeLevel = 'info' | 'degraded' | 'down'

export type GroupNotice = {
  level: GroupNoticeLevel
  message: string
  suggest_group?: string
  /** Unix seconds after which customers no longer see it. */
  ends_at?: number
}

export type GroupsData = {
  revision: number
  groups: GroupSettings[]
  /** null when the server could not count references in time. */
  usage: Record<string, GroupUsage> | null
  public_lines: Record<string, PublicLine>
  visibility_grants?: Record<string, string[]>
  /** Notices by group. Missing while the server cannot store them. */
  notices?: Record<string, GroupNotice>
  /** The server can update an announcement inside the same transaction. */
  notice_announcement?: boolean
}

export type GroupAccount = {
  user_id: number
  username: string
  display_name: string
  group: string
  grants: string[]
  rates: Record<string, number>
}

export type GroupAccountsData = {
  accounts: GroupAccount[]
  truncated: boolean
  personal_rates_enabled: boolean
  atomic_account_updates?: boolean
}

export type AccountRates = {
  revision: number
  enabled: boolean
  rules: { group: string; ratio: string; active?: boolean }[]
  available_groups: { group: string; inherited_ratio: number }[]
}

type Envelope<T> = { success: boolean; message?: string; data?: T }

const groupsURL = '/api/option/groups'
const groupsKey = ['admin-groups']
const accountsKey = ['admin-group-accounts']

function data<T>(response: { data: Envelope<T> }): T {
  const value = requireServerSuccess(response.data).data
  if (value === undefined) throw new Error('The server returned no data.')
  return value
}

export function useGroups() {
  const epoch = useAuthSessionEpoch()
  return useQuery({
    queryKey: [...groupsKey, epoch],
    gcTime: 0,
    queryFn: async ({ signal }) =>
      data(await api.get<Envelope<GroupsData>>(groupsURL, { signal })),
  })
}

export function useGroupAccounts() {
  const epoch = useAuthSessionEpoch()
  return useQuery({
    queryKey: [...accountsKey, epoch],
    gcTime: 0,
    queryFn: async ({ signal }) =>
      data(
        await api.get<Envelope<GroupAccountsData>>(`${groupsURL}/accounts`, {
          signal,
        })
      ),
  })
}

export function useAccountGroups(userId: number) {
  const epoch = useAuthSessionEpoch()
  return useQuery({
    queryKey: [...accountsKey, epoch, userId],
    gcTime: 0,
    queryFn: async ({ signal }) => {
      const [grants, rates] = await Promise.all([
        api.get<Envelope<{ revision: number; groups: string[] }>>(
          `/api/option/group-entitlements/${userId}`,
          { signal }
        ),
        api.get<Envelope<AccountRates>>('/api/option/user-group-pricing', {
          params: { user_id: userId },
          signal,
        }),
      ])
      return { grants: data(grants), rates: data(rates) }
    },
  })
}

type Revision = { revision: number }

export async function saveGroup(
  body: GroupSettings &
    Revision & {
      create?: boolean
      grant_users?: number[]
      revoke_users?: number[]
      public_line?: PublicLine
      unpublish?: boolean
    }
) {
  return data(await api.put<Envelope<Revision>>(groupsURL, body)).revision
}

export async function saveGroupRates(
  body: Revision & { rates: Record<string, number> }
) {
  return data(await api.put<Envelope<Revision>>(`${groupsURL}/rates`, body))
    .revision
}

/** An empty message clears the notice. */
export async function saveGroupNotice(
  body: GroupNotice & {
    group: string
    announcement?: string
    revision?: number
  }
) {
  requireServerSuccess(
    (await api.put<Envelope<unknown>>(`${groupsURL}/notice`, body)).data
  )
}

export async function deleteGroup(name: string, revision: number) {
  await api
    .delete<Envelope<Revision>>(groupsURL, { params: { name, revision } })
    .then(data)
}

export async function saveAccountChanges(
  userId: number,
  body: Revision & {
    groups?: string[]
    pricing_revision: number
    rates: { group: string; ratio: string | null }[]
  }
) {
  return data(
    await api.put<Envelope<Revision>>(`${groupsURL}/accounts/${userId}`, body)
  )
}

export function groupAccessDenied(error: unknown) {
  const status = getServerErrorStatus(error)
  return status === 401 || status === 403
}

export async function saveAccountGrants(
  userId: number,
  body: Revision & { groups: string[] }
) {
  await api
    .put<Envelope<Revision>>(`/api/option/group-entitlements/${userId}`, body)
    .then(data)
}

export async function saveAccountRate(body: {
  user_id: number
  group: string
  ratio: string | null
  expected_revision: number
}) {
  return data(
    await api.put<Envelope<Revision>>('/api/option/user-group-pricing', body)
  ).revision
}

/** Another administrator changed the groups after this page read them. */
export function isGroupConflict(error: unknown) {
  return (
    getServerErrorStatus(error) === 409 &&
    !getServerErrorSources(error).some(({ code }) =>
      ['GROUP_EXISTS', 'GROUP_IN_USE', 'IM21_ROLLOUT_LOCKED'].includes(
        String(code)
      )
    )
  )
}

export async function refreshGroups(client: QueryClient) {
  // A read that started before the save must not restore the old values.
  await Promise.all(
    [groupsKey, accountsKey].map((queryKey) =>
      client.cancelQueries({ queryKey })
    )
  )
  await Promise.all(
    [
      groupsKey,
      accountsKey,
      ['system-options'],
      ['groups'],
      ['pricing'],
      ['user-groups'],
      ['channel-status'],
      ['api-key-group-health'],
      ['public-model-lines'],
    ].map((queryKey) => client.invalidateQueries({ queryKey }))
  )
}
