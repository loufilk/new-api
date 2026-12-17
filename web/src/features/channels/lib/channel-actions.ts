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
import type { QueryClient } from '@tanstack/react-query'
import i18next from 'i18next'
import { toast } from 'sonner'

import type { AdminTableSelection } from '@/features/admin-table-selection'
import { getAuthSessionEpoch } from '@/lib/auth-session'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorStatus,
  getServerMessage,
} from '@/lib/server-error-message'

import {
  copyChannel,
  deleteChannel,
  testChannel,
  updateChannel,
  updateChannelStatus,
  batchUpdateChannelStatus,
  batchDeleteChannels,
  batchSetChannelTag,
  enableTagChannels,
  disableTagChannels,
  deleteDisabledChannels,
  fixChannelAbilities,
  editTagChannels,
  testAllChannels,
  updateAllChannelsBalance,
  getChannelBalanceTask,
  getCurrentChannelBalanceTask,
  type ChannelBalanceTask,
} from '../api'
import { CHANNEL_STATUS, ERROR_MESSAGES, SUCCESS_MESSAGES } from '../constants'
import type { ChannelTestResponse, CopyChannelParams } from '../types'

// ============================================================================
// Query Keys
// ============================================================================

export const channelsQueryKeys = {
  all: ['channels'] as const,
  defaultBaseURLs: () =>
    [...channelsQueryKeys.all, 'default_base_urls'] as const,
  lists: () => [...channelsQueryKeys.all, 'list'] as const,
  list: (params: Record<string, unknown>) =>
    [...channelsQueryKeys.lists(), params] as const,
  details: () => [...channelsQueryKeys.all, 'detail'] as const,
  detail: (id: number) => [...channelsQueryKeys.details(), id] as const,
  pluginCredentials: (id: number) =>
    [...channelsQueryKeys.detail(id), 'plugin_credentials'] as const,
}

function getChannelTestResponseTime(
  response: ChannelTestResponse
): number | undefined {
  const responseTime = response.data?.response_time
  if (typeof responseTime === 'number' && Number.isFinite(responseTime)) {
    return responseTime
  }

  if (
    typeof response.time === 'number' &&
    Number.isFinite(response.time) &&
    response.time > 0
  ) {
    return Math.round(response.time * 1000)
  }

  return undefined
}

function formatChannelTestDuration(responseTime?: number): string | undefined {
  if (responseTime === undefined) return undefined

  if (responseTime >= 1000) {
    return `${(responseTime / 1000).toFixed(2)} s`
  }

  return `${Math.max(1, Math.round(responseTime))} ms`
}

function getChannelTestLabel(options?: {
  channelName?: string
  testModel?: string
}): string {
  const channelName = options?.channelName?.trim()
  const testModel = options?.testModel?.trim()

  if (channelName && testModel) {
    return i18next.t('Channel {{name}} model {{model}}', {
      name: channelName,
      model: testModel,
    })
  }

  if (channelName) {
    return i18next.t('Channel {{name}}', { name: channelName })
  }

  if (testModel) {
    return i18next.t('Model {{model}}', { model: testModel })
  }

  return i18next.t('Channel')
}

// ============================================================================
// Single Channel Actions
// ============================================================================

/**
 * Enable a channel
 */
export async function handleEnableChannel(
  id: number,
  queryClient?: QueryClient,
  onSuccess?: () => void
): Promise<void> {
  try {
    const response = await updateChannelStatus(id, CHANNEL_STATUS.ENABLED)
    if (response.success) {
      toast.success(i18next.t(SUCCESS_MESSAGES.ENABLED))
      queryClient?.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      onSuccess?.()
    } else {
      handleServerError(response, i18next.t(ERROR_MESSAGES.UPDATE_FAILED))
    }
  } catch (error) {
    handleServerError(error, i18next.t(ERROR_MESSAGES.UPDATE_FAILED))
  }
}

/**
 * Disable a channel
 */
export async function handleDisableChannel(
  id: number,
  queryClient?: QueryClient,
  onSuccess?: () => void
): Promise<void> {
  try {
    const response = await updateChannelStatus(
      id,
      CHANNEL_STATUS.MANUAL_DISABLED
    )
    if (response.success) {
      toast.success(i18next.t(SUCCESS_MESSAGES.DISABLED))
      queryClient?.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      onSuccess?.()
    } else {
      handleServerError(response, i18next.t(ERROR_MESSAGES.UPDATE_FAILED))
    }
  } catch (error) {
    handleServerError(error, i18next.t(ERROR_MESSAGES.UPDATE_FAILED))
  }
}

/**
 * Toggle channel status (enable/disable)
 */
export async function handleToggleChannelStatus(
  id: number,
  currentStatus: number,
  queryClient?: QueryClient,
  onSuccess?: () => void
): Promise<void> {
  if (currentStatus === CHANNEL_STATUS.ENABLED) {
    await handleDisableChannel(id, queryClient, onSuccess)
  } else {
    await handleEnableChannel(id, queryClient, onSuccess)
  }
}

/**
 * Delete a channel
 */
export async function handleDeleteChannel(
  id: number,
  queryClient?: QueryClient,
  onSuccess?: () => void
): Promise<void> {
  try {
    const response = await deleteChannel(id)
    if (response.success) {
      toast.success(i18next.t(SUCCESS_MESSAGES.DELETED))
      queryClient?.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      onSuccess?.()
    } else {
      handleServerError(response, i18next.t(ERROR_MESSAGES.DELETE_FAILED))
    }
  } catch (error) {
    handleServerError(error, i18next.t(ERROR_MESSAGES.DELETE_FAILED))
  }
}

/**
 * Update a specific channel field (e.g., priority, weight)
 */
export async function handleUpdateChannelField(
  id: number,
  fieldName: string,
  value: number,
  queryClient?: QueryClient,
  onSuccess?: () => void
): Promise<void> {
  try {
    const response = await updateChannel(id, { [fieldName]: value })
    if (response.success) {
      // Show success toast with field name
      const fieldLabel =
        fieldName.charAt(0).toUpperCase() + fieldName.slice(1).toLowerCase()
      toast.success(
        i18next.t('{{field}} updated to {{value}}', {
          field: fieldLabel,
          value,
        })
      )
      queryClient?.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      onSuccess?.()
    } else {
      handleServerError(response, i18next.t(ERROR_MESSAGES.UPDATE_FAILED))
    }
  } catch (error) {
    handleServerError(error, i18next.t(ERROR_MESSAGES.UPDATE_FAILED))
  }
}

/**
 * Update a specific field for all channels with a tag
 */
export async function handleUpdateTagField(
  tag: string,
  fieldName: 'priority' | 'weight',
  value: number,
  queryClient?: QueryClient,
  onSuccess?: () => void
): Promise<void> {
  try {
    const params = { tag, [fieldName]: value }
    const response = await editTagChannels(params)
    if (response.success) {
      // Show success toast with field name
      const fieldLabel =
        fieldName.charAt(0).toUpperCase() + fieldName.slice(1).toLowerCase()
      toast.success(
        i18next.t('{{field}} updated to {{value}} for tag: {{tag}}', {
          field: fieldLabel,
          value,
          tag,
        })
      )
      queryClient?.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      onSuccess?.()
    } else {
      handleServerError(response, i18next.t(ERROR_MESSAGES.UPDATE_FAILED))
    }
  } catch (error) {
    handleServerError(error, i18next.t(ERROR_MESSAGES.UPDATE_FAILED))
  }
}

/**
 * Test channel connectivity
 */
export async function handleTestChannel(
  id: number,
  options?: {
    channelName?: string
    testModel?: string
    endpointType?: string
    stream?: boolean
    silent?: boolean
  },
  onTestComplete?: (
    success: boolean,
    responseTime?: number,
    error?: string,
    errorCode?: string
  ) => void
): Promise<void> {
  const payload =
    options && (options.testModel || options.endpointType || options.stream)
      ? {
          ...(options.testModel ? { model: options.testModel } : {}),
          ...(options.endpointType
            ? { endpoint_type: options.endpointType }
            : {}),
          ...(options.stream ? { stream: true } : {}),
        }
      : undefined

  try {
    const response = await testChannel(id, payload)
    const responseTime = getChannelTestResponseTime(response)
    const duration = formatChannelTestDuration(responseTime)
    const target = getChannelTestLabel(options)
    if (response.success) {
      if (!options?.silent) {
        toast.success(
          i18next.t('{{target}} test succeeded', { target }),
          duration
            ? {
                description: i18next.t('Response time: {{duration}}', {
                  duration,
                }),
              }
            : undefined
        )
      }
      onTestComplete?.(true, responseTime)
    } else {
      const errorMsg =
        getServerMessage(response) || i18next.t(ERROR_MESSAGES.TEST_FAILED)
      if (!options?.silent) {
        handleServerError(response, undefined, {
          title: i18next.t('{{target}} test failed', { target }),
          description: response.error_code
            ? `${errorMsg} (${response.error_code})`
            : errorMsg,
        })
      }
      onTestComplete?.(false, responseTime, errorMsg, response.error_code)
    }
  } catch (_error: unknown) {
    const err = _error as { response?: { data?: unknown } }
    const errorMsg =
      getServerMessage(err?.response?.data) ||
      i18next.t(ERROR_MESSAGES.TEST_FAILED)
    const target = getChannelTestLabel(options)
    if (!options?.silent) {
      handleServerError(_error, undefined, {
        title: i18next.t('{{target}} test failed', { target }),
        description: errorMsg,
      })
    }
    onTestComplete?.(false, undefined, errorMsg)
  }
}

/**
 * Copy a channel
 */
export async function handleCopyChannel(
  id: number,
  params: CopyChannelParams,
  queryClient?: QueryClient,
  onSuccess?: (newId: number) => void
): Promise<void> {
  try {
    const response = await copyChannel(id, params)
    if (response.success) {
      toast.success(i18next.t(SUCCESS_MESSAGES.COPIED))
      queryClient?.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      onSuccess?.(response.data?.id ?? 0)
    } else {
      handleServerError(response, i18next.t('Failed to copy channel'))
    }
  } catch (error) {
    handleServerError(error, i18next.t('Failed to copy channel'))
  }
}

// ============================================================================
// Batch Actions
// ============================================================================

type ChannelBatchCommand = Pick<AdminTableSelection, 'isCurrent' | 'run'> & {
  onUnauthorized: () => void
  reconcile: () => void
}

function finishChannelBatch(confirmed: boolean, command?: ChannelBatchCommand) {
  const showResult = !command || command.isCurrent()
  if (confirmed) command?.reconcile()
  return showResult
}

function reportChannelBatchError(
  error: unknown,
  message: string,
  command?: ChannelBatchCommand
) {
  if (command && !command.isCurrent()) return
  if (command && getServerErrorStatus(error) === 401) {
    command.onUnauthorized()
    return
  }
  handleServerError(error, message)
}

/**
 * Batch delete channels
 */
export async function handleBatchDelete(
  ids: number[],
  queryClient?: QueryClient,
  onSuccess?: (deletedCount?: number) => void,
  command?: ChannelBatchCommand
): Promise<void> {
  if (command && !command.isCurrent()) return
  if (ids.length === 0) {
    toast.error(i18next.t('No channels selected'))
    return
  }

  try {
    const response = command
      ? await command.run((config) => batchDeleteChannels({ ids }, config))
      : await batchDeleteChannels({ ids })
    if (!finishChannelBatch(response.success, command)) return
    if (response.success) {
      const count = response.data
      if (count == null) {
        toast.info(`${i18next.t('Deleted')}: ${i18next.t('Unknown')}`)
      } else {
        const message = i18next.t('{{count}} channel(s) deleted', { count })
        if (count === ids.length) toast.success(message)
        else toast.info(message)
      }
      if (!command)
        queryClient?.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      onSuccess?.(count ?? undefined)
    } else {
      handleServerError(response, i18next.t(ERROR_MESSAGES.DELETE_FAILED))
    }
  } catch (error) {
    reportChannelBatchError(
      error,
      i18next.t(ERROR_MESSAGES.DELETE_FAILED),
      command
    )
  }
}

/**
 * Batch enable channels
 */
export async function handleBatchEnable(
  ids: number[],
  queryClient?: QueryClient,
  onSuccess?: () => void,
  command?: ChannelBatchCommand
): Promise<void> {
  if (command && !command.isCurrent()) return
  if (ids.length === 0) {
    toast.error(i18next.t('No channels selected'))
    return
  }

  try {
    const response = command
      ? await command.run((config) =>
          batchUpdateChannelStatus(ids, CHANNEL_STATUS.ENABLED, config)
        )
      : await batchUpdateChannelStatus(ids, CHANNEL_STATUS.ENABLED)
    const successCount = response.success ? response.data || 0 : 0
    if (!finishChannelBatch(successCount > 0, command)) return
    const failCount = ids.length - successCount

    if (successCount > 0) {
      toast.success(
        i18next.t('{{count}} channel(s) enabled', { count: successCount })
      )
      if (!command)
        queryClient?.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      onSuccess?.()
    }

    if (!response.success) {
      handleServerError(response, i18next.t('Failed to enable channels'))
    } else if (failCount > 0) {
      toast.error(
        i18next.t('{{count}} channel(s) failed to enable', { count: failCount })
      )
    }
  } catch (error) {
    reportChannelBatchError(
      error,
      i18next.t('Failed to enable channels'),
      command
    )
  }
}

/**
 * Batch disable channels
 */
export async function handleBatchDisable(
  ids: number[],
  queryClient?: QueryClient,
  onSuccess?: () => void,
  command?: ChannelBatchCommand
): Promise<void> {
  if (command && !command.isCurrent()) return
  if (ids.length === 0) {
    toast.error(i18next.t('No channels selected'))
    return
  }

  try {
    const response = command
      ? await command.run((config) =>
          batchUpdateChannelStatus(ids, CHANNEL_STATUS.MANUAL_DISABLED, config)
        )
      : await batchUpdateChannelStatus(ids, CHANNEL_STATUS.MANUAL_DISABLED)
    const successCount = response.success ? response.data || 0 : 0
    if (!finishChannelBatch(successCount > 0, command)) return
    const failCount = ids.length - successCount

    if (successCount > 0) {
      toast.success(
        i18next.t('{{count}} channel(s) disabled', { count: successCount })
      )
      if (!command)
        queryClient?.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      onSuccess?.()
    }

    if (!response.success) {
      handleServerError(response, i18next.t('Failed to disable channels'))
    } else if (failCount > 0) {
      toast.error(
        i18next.t('{{count}} channel(s) failed to disable', {
          count: failCount,
        })
      )
    }
  } catch (error) {
    reportChannelBatchError(
      error,
      i18next.t('Failed to disable channels'),
      command
    )
  }
}

/**
 * Batch set tag
 */
export async function handleBatchSetTag(
  ids: number[],
  tag: string | null,
  queryClient?: QueryClient,
  onSuccess?: () => void,
  command?: ChannelBatchCommand
): Promise<void> {
  if (command && !command.isCurrent()) return
  if (ids.length === 0) {
    toast.error(i18next.t('No channels selected'))
    return
  }

  try {
    const response = command
      ? await command.run((config) => batchSetChannelTag({ ids, tag }, config))
      : await batchSetChannelTag({ ids, tag })
    if (!finishChannelBatch(response.success, command)) return
    if (response.success) {
      toast.success(i18next.t(SUCCESS_MESSAGES.TAG_SET))
      if (!command)
        queryClient?.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      onSuccess?.()
    } else {
      handleServerError(response, i18next.t('Failed to set tag'))
    }
  } catch (error) {
    reportChannelBatchError(error, i18next.t('Failed to set tag'), command)
  }
}

// ============================================================================
// Tag-Based Actions
// ============================================================================

/**
 * Enable all channels with a tag
 */
export async function handleEnableTagChannels(
  tag: string,
  queryClient?: QueryClient,
  onSuccess?: () => void
): Promise<void> {
  try {
    const response = await enableTagChannels(tag)
    if (response.success) {
      toast.success(
        i18next.t('Enabled all channels with tag: {{tag}}', { tag })
      )
      queryClient?.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      onSuccess?.()
    } else {
      handleServerError(response, i18next.t('Failed to enable tag channels'))
    }
  } catch (error) {
    handleServerError(error, i18next.t('Failed to enable tag channels'))
  }
}

/**
 * Disable all channels with a tag
 */
export async function handleDisableTagChannels(
  tag: string,
  queryClient?: QueryClient,
  onSuccess?: () => void
): Promise<void> {
  try {
    const response = await disableTagChannels(tag)
    if (response.success) {
      toast.success(
        i18next.t('Disabled all channels with tag: {{tag}}', { tag })
      )
      queryClient?.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      onSuccess?.()
    } else {
      handleServerError(response, i18next.t('Failed to disable tag channels'))
    }
  } catch (error) {
    handleServerError(error, i18next.t('Failed to disable tag channels'))
  }
}

// ============================================================================
// System Actions
// ============================================================================

/**
 * Delete all disabled channels
 */
export async function handleDeleteAllDisabled(
  queryClient?: QueryClient,
  onSuccess?: (deletedCount: number) => void
): Promise<void> {
  try {
    const response = await deleteDisabledChannels()
    if (response.success) {
      toast.success(
        i18next.t('{{count}} disabled channel(s) deleted', {
          count: response.data || 0,
        })
      )
      queryClient?.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      onSuccess?.(response.data || 0)
    } else {
      handleServerError(
        response,
        i18next.t('Failed to delete disabled channels')
      )
    }
  } catch (error) {
    handleServerError(error, i18next.t('Failed to delete disabled channels'))
  }
}

/**
 * Repair channel consistency
 */
export async function handleFixAbilities(
  queryClient?: QueryClient,
  onSuccess?: (result: { success: number; fails: number }) => void
): Promise<void> {
  try {
    const response = await fixChannelAbilities()
    if (response.success && response.data) {
      toast.success(
        i18next.t(
          'Channel consistency repaired: {{success}} succeeded, {{fails}} failed',
          {
            success: response.data.success,
            fails: response.data.fails,
          }
        )
      )
      queryClient?.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      onSuccess?.(response.data)
    } else {
      handleServerError(
        response,
        i18next.t('Failed to repair channel consistency')
      )
    }
  } catch (error) {
    handleServerError(error, i18next.t('Failed to repair channel consistency'))
  }
}

/**
 * Test all enabled channels
 */
export async function handleTestAllChannels(
  queryClient?: QueryClient,
  onSuccess?: () => void
): Promise<void> {
  try {
    const response = await testAllChannels()
    if (response.success) {
      toast.success(
        i18next.t(
          'Testing all enabled channels started. Please refresh to see results.'
        )
      )
      queryClient?.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      onSuccess?.()
    } else {
      handleServerError(
        response,
        i18next.t('Failed to start testing all channels')
      )
    }
  } catch (error) {
    handleServerError(error, i18next.t('Failed to test all channels'))
  }
}

const BALANCE_UPDATE_POLL_MS = 5_000
const followedBalanceUpdates = new Set<string>()
const startingBalanceUpdates = new Set<number>()

async function followBalanceUpdate(
  taskId: string,
  epoch: number,
  queryClient?: QueryClient
): Promise<void> {
  const reloadList = () =>
    queryClient?.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
  let reloadedAt = 0
  let failures = 0
  while (getAuthSessionEpoch() === epoch) {
    const delay = Math.min(BALANCE_UPDATE_POLL_MS * 2 ** failures, 30_000)
    await new Promise((resolve) => setTimeout(resolve, delay))
    if (getAuthSessionEpoch() !== epoch) return
    let task: ChannelBalanceTask | null | undefined
    try {
      const response = await getChannelBalanceTask(taskId)
      if (getAuthSessionEpoch() !== epoch) return
      task = response.success ? response.data : null
    } catch {
      if (getAuthSessionEpoch() !== epoch) return
    }
    if (!task || task.task_id !== taskId) {
      failures += 1
      if (failures >= 4) {
        void reloadList()
        toast.error(
          i18next.t(
            'Balance update status is unavailable. Check the latest status instead of starting it again.'
          )
        )
        return
      }
      continue
    }
    failures = 0
    const processed = task.state?.processed ?? 0
    const ended = task.status === 'succeeded' || task.status === 'failed'
    if (ended || processed > reloadedAt) {
      reloadedAt = processed
      void reloadList()
    }
    if (task.status === 'succeeded') {
      toast.success(i18next.t('All balances updated'))
      return
    }
    if (task.status === 'failed') {
      toast.error(i18next.t('Balance update failed'), {
        description: task.error || undefined,
      })
      return
    }
  }
}

function trackBalanceUpdate(
  taskId: string,
  queryClient: QueryClient | undefined,
  epoch: number
) {
  const scope = `${epoch}:${taskId}`
  if (followedBalanceUpdates.has(scope)) return
  followedBalanceUpdates.add(scope)
  void followBalanceUpdate(taskId, epoch, queryClient).finally(() =>
    followedBalanceUpdates.delete(scope)
  )
}

/** Observe the latest task only. This endpoint cannot start another update. */
export async function checkChannelBalanceUpdate(
  queryClient?: QueryClient,
  options?: { quiet?: boolean; signal?: AbortSignal }
): Promise<void> {
  const epoch = getAuthSessionEpoch()
  const isCurrent = () =>
    !options?.signal?.aborted && getAuthSessionEpoch() === epoch
  try {
    const response = await getCurrentChannelBalanceTask(options?.signal)
    if (!isCurrent()) return
    if (!response.success) throw response
    const task = response.data
    if (task?.status === 'pending' || task?.status === 'running') {
      trackBalanceUpdate(task.task_id, queryClient, epoch)
      if (!options?.quiet) {
        toast.info(i18next.t('A balance update is already running'))
      }
    } else if (!options?.quiet) {
      if (task?.status === 'succeeded') {
        void queryClient?.invalidateQueries({
          queryKey: channelsQueryKeys.lists(),
        })
        toast.success(i18next.t('Latest balance update completed.'))
      } else if (task?.status === 'failed') {
        toast.error(i18next.t('Latest balance update failed.'), {
          description: task.error || undefined,
        })
      } else {
        toast.info(i18next.t('No balance update was found.'))
      }
    }
  } catch {
    if (isCurrent() && !options?.quiet) {
      toast.error(
        i18next.t(
          'Balance update status is unavailable. Check the latest status instead of starting it again.'
        )
      )
    }
  }
}

export async function handleUpdateAllBalances(
  queryClient?: QueryClient,
  onSuccess?: () => void
): Promise<void> {
  const epoch = getAuthSessionEpoch()
  if (startingBalanceUpdates.has(epoch)) return
  startingBalanceUpdates.add(epoch)
  try {
    const response = await updateAllChannelsBalance()
    if (getAuthSessionEpoch() !== epoch) return
    if (!response.success) {
      handleServerError(response, i18next.t('Failed to update all balances'))
      return
    }
    const taskId = response.data?.task_id
    if (!taskId) throw new Error('Missing balance update receipt')
    if (response.data?.started === false) {
      toast.info(
        getServerMessage(response) ||
          i18next.t('A balance update is already running')
      )
    } else {
      toast.success(
        i18next.t(
          'Balances are updating in the background. The list will refresh on its own.'
        )
      )
      onSuccess?.()
    }
    trackBalanceUpdate(taskId, queryClient, epoch)
  } catch (error) {
    if (getAuthSessionEpoch() !== epoch) return
    const status = getServerErrorStatus(error)
    if (status && status < 500 && status !== 429) {
      handleServerError(error, i18next.t('Failed to update all balances'))
      return
    }
    toast.info(
      i18next.t(
        'Could not confirm the balance update. Checking the latest task.'
      )
    )
    // GET only: never repeat an update whose acknowledgement may have been lost.
    await checkChannelBalanceUpdate(queryClient)
  } finally {
    startingBalanceUpdates.delete(epoch)
  }
}
