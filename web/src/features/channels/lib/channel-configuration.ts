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
import type { FieldErrors, FieldPath } from 'react-hook-form'

import { cn } from '@/lib/utils'

import type { TaskPluginOption } from '../api'
import {
  CHANNEL_TYPE_OLLAMA,
  CHANNEL_TYPE_TASK_PLUGIN,
  CLAUDE_FIELD_PASSTHROUGH_TYPES,
  CLAUDE_NATIVE_CHANNELS,
  OPENAI_FIELD_PASSTHROUGH_TYPES,
} from '../constants'
import {
  CHANNEL_TYPE_ADVANCED_CUSTOM,
  parseAdvancedCustomConfig,
} from './advanced-custom'
import type { ChannelFormValues } from './channel-form'
import {
  getHeaderPassthroughState,
  setHeaderPassthrough,
} from './header-passthrough'
import { isBuiltinChannelModelFetchable } from './model-discovery-capability'
import { supportsResponsesWebSocket } from './responses-websocket'

export type ChannelProviderTarget =
  | { kind: 'builtin'; type: number }
  | { kind: 'plugin'; key: string }

// At least one HTTP text route uses the shared event scanner (or the
// equivalent Claude stream in Bedrock). This is not a guarantee for every
// request: the relay alone can verify a clean end with zero upstream events.
const EMPTY_STREAM_WAIVER_TYPES = new Set([
  1, 3, 4, 7, 8, 14, 15, 17, 19, 20, 22, 23, 24, 25, 26, 27, 31, 33, 35, 37, 39,
  40, 41, 42, 43, 45, 46, 47, 48, 53, 57, 59, 60, 62, 63,
])

const TEXT_STREAM_PATHS = new Set([
  '/v1/chat/completions',
  '/v1/completions',
  '/v1/responses',
  '/v1/messages',
  '/v1beta/models/{model}:generateContent',
  '/v1beta/models/{model}:streamGenerateContent',
])

export function supportsEmptyStreamWaiver(
  type: number,
  plugin?: TaskPluginOption,
  advancedCustom?: string
): boolean {
  if (type === CHANNEL_TYPE_TASK_PLUGIN) {
    // Task, HTTP relay and WebSocket plugins share the same channel type.
    return (
      plugin?.provider === true &&
      plugin.relayPaths?.some((path) => TEXT_STREAM_PATHS.has(path)) === true
    )
  }
  if (type === CHANNEL_TYPE_ADVANCED_CUSTOM) {
    return (
      parseAdvancedCustomConfig(advancedCustom)?.advanced_routes?.some(
        (route) => TEXT_STREAM_PATHS.has(route.incoming_path?.trim() ?? '')
      ) === true
    )
  }
  return EMPTY_STREAM_WAIVER_TYPES.has(type)
}

export type ChannelConfigurationStatus = 'idle' | 'configured' | 'error'

export function channelConfigurationBlockClassName(
  status: ChannelConfigurationStatus,
  className?: string
) {
  return cn(
    'border-border/60 rounded-lg border p-4 transition-colors',
    status === 'error' && 'border-destructive/50 ring-destructive/20 ring-1',
    className
  )
}

/** The cards of the advanced block and the form fields each one holds. */
const ADVANCED_BLOCKS = {
  passthrough: [
    'pass_through_body_enabled',
    'header_passthrough_enabled',
    'allow_service_tier',
    'disable_store',
    'allow_safety_identifier',
    'allow_include_obfuscation',
    'allow_inference_geo',
    'allow_speed',
  ],
  claudeRequests: ['claude_native_passthrough', 'claude_beta_query'],
  overrideRules: [
    'status_code_mapping',
    'param_override',
    'request_plugins',
    'header_override',
  ],
  requestProcessing: [
    'force_format',
    'thinking_to_content',
    'responses_websocket_enabled',
    'ollama_openai_chat',
    'system_prompt',
    'system_prompt_override',
  ],
  network: [
    'proxy',
    'http_protocol',
    'http2_connection_shards',
    'tls_insecure_skip_verify',
    'disable_task_polling_sleep',
  ],
  upstreamModelDetection: [
    'upstream_model_update_check_enabled',
    'upstream_model_update_auto_sync_enabled',
    'upstream_model_update_ignored_models',
  ],
  testing: ['test_model', 'auto_ban'],
  internalNotes: ['tag', 'remark', 'model_owned_by'],
} as const satisfies Record<string, readonly FieldPath<ChannelFormValues>[]>

export type ChannelAdvancedBlock = keyof typeof ADVANCED_BLOCKS

const ADVANCED_FIELDS: ReadonlySet<string> = new Set(
  Object.values(ADVANCED_BLOCKS).flat()
)

/** Whether a field sits in the advanced block, which starts closed. */
export function isAdvancedChannelField(field: string): boolean {
  return ADVANCED_FIELDS.has(field)
}

function hasConfiguredJson(value: string | undefined): boolean {
  const trimmed = value?.trim()
  if (!trimmed || trimmed === 'null') return false
  try {
    const parsed = JSON.parse(trimmed)
    if (Array.isArray(parsed)) return parsed.length > 0
    if (typeof parsed === 'object') return Object.keys(parsed).length > 0
  } catch {
    // Preserve the presence of invalid input; validation errors take precedence.
  }
  return true
}

/**
 * Which advanced cards differ from the defaults or hold an error. `plugin` is
 * the plugin a plugin channel is bound to; what it can serve decides which
 * settings apply.
 */
export function getChannelAdvancedStatus(
  values: ChannelFormValues,
  errors: FieldErrors<ChannelFormValues>,
  plugin?: Pick<TaskPluginOption, 'provider' | 'responsesWebsocket'>
): Record<ChannelAdvancedBlock, ChannelConfigurationStatus> {
  const pluginChannel = values.type === CHANNEL_TYPE_TASK_PLUGIN
  const relays = !pluginChannel || plugin?.provider === true
  const openaiPassthrough =
    relays && OPENAI_FIELD_PASSTHROUGH_TYPES.has(values.type)
  const claudePassthrough =
    relays && CLAUDE_FIELD_PASSTHROUGH_TYPES.has(values.type)
  const headersPassedThrough = values.header_override?.trim()
    ? getHeaderPassthroughState(values.header_override) === 'enabled'
    : values.header_passthrough_enabled === true
  const configured: Record<ChannelAdvancedBlock, boolean> = {
    testing: Boolean(values.test_model?.trim() || (values.auto_ban ?? 1) !== 1),
    overrideRules:
      hasConfiguredJson(values.status_code_mapping) ||
      hasConfiguredJson(values.param_override) ||
      Boolean(values.request_plugins?.length) ||
      hasConfiguredJson(setHeaderPassthrough(values.header_override, false)),
    requestProcessing: Boolean(
      (values.type === 1 && values.force_format) ||
      values.thinking_to_content ||
      ((supportsResponsesWebSocket(values.type) ||
        (pluginChannel && plugin?.responsesWebsocket === true)) &&
        values.responses_websocket_enabled) ||
      (values.type === CHANNEL_TYPE_OLLAMA && values.ollama_openai_chat) ||
      values.system_prompt?.trim() ||
      values.system_prompt_override
    ),
    passthrough: Boolean(
      values.pass_through_body_enabled ||
      headersPassedThrough ||
      ((openaiPassthrough || claudePassthrough) &&
        (values.allow_service_tier || values.allow_inference_geo)) ||
      (openaiPassthrough &&
        (values.disable_store ||
          values.allow_safety_identifier ||
          values.allow_include_obfuscation)) ||
      (claudePassthrough && values.allow_speed)
    ),
    claudeRequests:
      CLAUDE_NATIVE_CHANNELS.includes(values.type) &&
      Boolean(
        values.claude_native_passthrough ||
        (values.type === 14 && values.claude_beta_query)
      ),
    network: Boolean(
      values.proxy?.trim() ||
      (values.http_protocol && values.http_protocol !== 'auto') ||
      (values.http2_connection_shards ?? 1) > 1 ||
      values.tls_insecure_skip_verify ||
      values.disable_task_polling_sleep
    ),
    upstreamModelDetection:
      (isBuiltinChannelModelFetchable(values) ||
        (pluginChannel && plugin?.provider === true)) &&
      Boolean(
        values.upstream_model_update_check_enabled ||
        values.upstream_model_update_auto_sync_enabled ||
        values.upstream_model_update_ignored_models?.trim()
      ),
    internalNotes: Boolean(
      values.tag?.trim() ||
      values.remark?.trim() ||
      values.model_owned_by?.trim()
    ),
  }
  const status = {} as Record<ChannelAdvancedBlock, ChannelConfigurationStatus>
  for (const block of Object.keys(ADVANCED_BLOCKS) as ChannelAdvancedBlock[]) {
    status[block] = configured[block] ? 'configured' : 'idle'
    if (ADVANCED_BLOCKS[block].some((field) => Boolean(errors[field]))) {
      status[block] = 'error'
    }
  }
  return status
}
