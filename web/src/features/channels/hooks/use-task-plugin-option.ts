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
import {
  type QueryState,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { useCallback, useLayoutEffect, useRef } from 'react'

import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import {
  getServerErrorStatus,
  requireServerSuccess,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { getTaskPluginOptions, type TaskPluginOption } from '../api'
import { CHANNEL_TYPE_TASK_PLUGIN } from '../constants'
import { parseChannelSettings } from '../lib/channel-utils'
import { isBuiltinChannelModelFetchable } from '../lib/model-discovery-capability'
import type { Channel } from '../types'

const pluginOptionsKey = ['task-plugin-options']

/** Whether the user may read the plugin options, which only binding needs. */
function canBindTaskPlugins(user: Parameters<typeof hasPermission>[0]) {
  return hasPermission(
    user,
    ADMIN_PERMISSION_RESOURCES.TASK_PLUGIN,
    ADMIN_PERMISSION_ACTIONS.BIND
  )
}

function useCanBindTaskPlugins() {
  return canBindTaskPlugins(useAuthStore((s) => s.auth.user))
}

function usePluginOptions(pluginKey?: string) {
  const canBind = useCanBindTaskPlugins()
  const query = useQuery({
    queryKey: pluginOptionsKey,
    queryFn: async () => requireServerSuccess(await getTaskPluginOptions()),
    enabled: Boolean(pluginKey) && canBind,
    staleTime: 60 * 1000,
  })
  return { canBind, query }
}

/**
 * The plugin option for a plugin key, from the plugin options the channel
 * pages share. Undefined without a key or without the bind permission.
 */
export function useTaskPluginOption(pluginKey?: string) {
  const { query } = usePluginOptions(pluginKey)
  return query.data?.find((item) => item.key === pluginKey)
}

type PluginQuery = Pick<
  QueryState<TaskPluginOption[]>,
  'status' | 'fetchStatus' | 'data'
>

function readRelayPaths(key: string, query?: PluginQuery) {
  if (!query || query.fetchStatus !== 'idle' || query.status === 'pending') {
    return 'pending'
  }
  if (query.status === 'error') return 'error'
  if (!Array.isArray(query.data)) return 'invalid'
  const matches = query.data.filter((item) => item?.key === key)
  if (!matches.length) return 'missing'
  const plugin = matches[0]
  const paths = plugin.relayPaths
  if (
    matches.length !== 1 ||
    !Array.isArray(paths) ||
    !paths.every((path) => typeof path === 'string' && path.startsWith('/')) ||
    (paths.length > 0 && plugin.provider !== true)
  ) {
    return 'invalid'
  }
  return paths
}

function canRetryRoutes(error: unknown) {
  const status = getServerErrorStatus(error)
  // Keep authentication and the application's HTTP 500 redirect in charge.
  return status === undefined || [408, 429, 502, 503, 504].includes(status)
}

/** Only built-in channels (null) allow unfiltered manual test endpoints. */
export function useChannelTestRoutes(
  channel: Pick<Channel, 'type' | 'setting'>
) {
  const client = useQueryClient()
  const builtin = channel.type !== CHANNEL_TYPE_TASK_PLUGIN
  const key = builtin
    ? undefined
    : parseChannelSettings(channel.setting)?.task_plugin_key
  const pluginKey = typeof key === 'string' && key.trim() ? key : undefined
  const { canBind, query } = usePluginOptions(pluginKey)

  function currentRoutes() {
    if (builtin) return null
    if (!canBind) return 'restricted'
    if (!pluginKey) return 'unbound'
    if (query.isPlaceholderData) return 'pending'
    if (
      query.isStale &&
      query.status === 'success' &&
      client.getQueryState(pluginOptionsKey)?.isInvalidated
    ) {
      return 'pending'
    }
    return readRelayPaths(pluginKey, query)
  }

  // A batch may outlive the render that launched it. Check live authority
  // before each override, even before a cache notification reaches React.
  const activeKey = useRef<string | undefined>(undefined)
  useLayoutEffect(() => {
    activeKey.current = pluginKey
    return () => {
      activeKey.current = undefined
    }
  }, [pluginKey])
  const readableKey = useCallback(
    () =>
      pluginKey &&
      activeKey.current === pluginKey &&
      canBindTaskPlugins(useAuthStore.getState().auth.user)
        ? pluginKey
        : undefined,
    [pluginKey]
  )
  const canUsePath = useCallback(
    (path?: string) => {
      if (builtin || !path) return true
      const key = readableKey()
      if (!key) return false
      const state = client.getQueryState<TaskPluginOption[]>(pluginOptionsKey)
      if (state?.isInvalidated) return false
      const current = readRelayPaths(key, state)
      return Array.isArray(current) && current.includes(path)
    },
    [builtin, client, readableKey]
  )

  const routes = currentRoutes()
  const showRetry =
    (routes === 'error' && canRetryRoutes(query.error)) ||
    (routes === 'pending' &&
      query.status !== 'success' &&
      query.errorUpdateCount > 0 &&
      canRetryRoutes(query.error))
  function retry() {
    if (!readableKey()) return
    const state = client.getQueryState(pluginOptionsKey)
    if (
      state?.status === 'error' &&
      state.fetchStatus === 'idle' &&
      canRetryRoutes(state.error)
    ) {
      void query.refetch({ cancelRefetch: false })
    }
  }
  return { routes, canUsePath, retry: showRetry ? retry : undefined }
}

/**
 * Whether a saved channel can list its upstream models: a fetchable channel
 * type, or a plugin channel whose plugin has relay routes. Without the bind
 * permission a plugin's routes are unknown, so the action stays and the
 * server answers whether the plugin can list models.
 */
export function useChannelModelFetchable(
  channel: Pick<Channel, 'type' | 'setting' | 'base_url'>
) {
  const canBind = useCanBindTaskPlugins()
  const pluginKey =
    channel.type === CHANNEL_TYPE_TASK_PLUGIN
      ? parseChannelSettings(channel.setting)?.task_plugin_key
      : undefined
  const plugin = useTaskPluginOption(pluginKey)
  if (isBuiltinChannelModelFetchable(channel)) return true
  if (!pluginKey) return false
  return !canBind || plugin?.provider === true
}

/**
 * Whether a channel's balance can be queried: always for a built-in channel
 * type, which the server answers for, and for a plugin channel only when its
 * plugin can query one. Without the bind permission the plugin's abilities
 * are unknown, so the action stays and the server answers.
 */
export function useChannelBalanceQueryable(
  channel: Pick<Channel, 'type' | 'setting'>
) {
  const canBind = useCanBindTaskPlugins()
  const pluginKey =
    channel.type === CHANNEL_TYPE_TASK_PLUGIN
      ? parseChannelSettings(channel.setting)?.task_plugin_key
      : undefined
  const plugin = useTaskPluginOption(pluginKey)
  return (
    channel.type !== CHANNEL_TYPE_TASK_PLUGIN ||
    !canBind ||
    plugin?.balance === true
  )
}
