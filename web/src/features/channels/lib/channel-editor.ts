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
import type { ChannelFormValues } from './channel-form'
import { parseModelsString } from './model-mapping-validation'

/** Settings an account without the sensitive-write permission may not change. */
export const SENSITIVE_FORM_FIELDS = [
  'type',
  'base_url',
  'key',
  'openai_organization',
  'other',
  'key_mode',
  'param_override',
  'header_override',
  'header_passthrough_enabled',
  'settings',
  'setting',
  'advanced_custom',
  'is_enterprise_account',
  'vertex_key_type',
  'vertex_project_id',
  'vertex_api_version',
  'aws_key_type',
  'aws_api_type',
  'azure_responses_version',
  'force_format',
  'thinking_to_content',
  'proxy',
  'http_protocol',
  'http2_connection_shards',
  'tls_insecure_skip_verify',
  'no_charge_empty_failure',
  'pass_through_body_enabled',
  'claude_native_passthrough',
  'responses_websocket_enabled',
  'system_prompt',
  'system_prompt_override',
  'allow_service_tier',
  'disable_store',
  'allow_safety_identifier',
  'allow_include_obfuscation',
  'allow_inference_geo',
  'allow_speed',
  'claude_beta_query',
  'ollama_openai_chat',
  'disable_task_polling_sleep',
  'upstream_model_update_check_enabled',
  'upstream_model_update_auto_sync_enabled',
  'upstream_model_update_ignored_models',
  'plugin_config',
  'plugin_config_draft',
] satisfies (keyof ChannelFormValues)[]

export type ModelMappingGuardrail = {
  invalidJson: boolean
  entries: Array<{ source: string; target: string }>
  /** Request names that customers cannot call yet. */
  missingSourceModels: string[]
  /** Upstream names that customers can still see. */
  exposedTargetModels: string[]
}

const EMPTY_GUARDRAIL: ModelMappingGuardrail = {
  invalidJson: false,
  entries: [],
  missingSourceModels: [],
  exposedTargetModels: [],
}

function parseRecord(text: string | undefined): Record<string, unknown> | null {
  try {
    const parsed: unknown = JSON.parse(text?.trim() || '{}')
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed)
      ? (parsed as Record<string, unknown>)
      : null
  } catch {
    return null
  }
}

export function getModelMappingGuardrail(
  mapping: string | undefined,
  models: string[]
): ModelMappingGuardrail {
  const parsed = parseRecord(mapping)
  if (!parsed) return { ...EMPTY_GUARDRAIL, invalidJson: true }
  const entries = Object.entries(parsed)
    .map(([source, target]) => ({
      source: source.trim(),
      target: String(target ?? '').trim(),
    }))
    .filter((entry) => entry.source && entry.target)
  const listed = new Set(models)
  return {
    invalidJson: false,
    entries,
    missingSourceModels: [
      ...new Set(
        entries
          .map((entry) => entry.source)
          .filter((source) => !listed.has(source))
      ),
    ],
    exposedTargetModels: [
      ...new Set(
        entries
          .map((entry) => entry.target)
          .filter((target) => listed.has(target))
      ),
    ],
  }
}

/** The complete text pairs of a mapping, or null when it cannot be read. */
export function getMappingPairs(
  mapping: string
): Array<{ from: string; to: string }> | null {
  const parsed = parseRecord(mapping)
  if (!parsed) return null
  return Object.entries(parsed).flatMap(([rawFrom, rawTo]) => {
    if (typeof rawTo !== 'string') return []
    const from = rawFrom.trim()
    const to = rawTo.trim()
    return from && to ? [{ from, to }] : []
  })
}

/**
 * Mappings already reflected in the model list count as synced, so the
 * redirect sync only reverts changes it made for the channel being edited.
 */
export function getModelMappingSyncBaseline(
  mapping: string,
  modelsValue: string
): { aliases: Set<string>; targets: Set<string> } {
  const aliases = new Set<string>()
  const targets = new Set<string>()
  const models = new Set(parseModelsString(modelsValue))
  for (const { from, to } of getMappingPairs(mapping) ?? []) {
    if (models.has(from)) aliases.add(from)
    if (!models.has(to)) targets.add(to)
  }
  return { aliases, targets }
}

export function formatModelNames(models: string[]): string {
  return models.map((model) => `"${model}"`).join(', ')
}

export function getUpstreamUpdateMeta(settings: string | undefined): {
  lastCheckTime: string
  detectedModels: string[]
} {
  const parsed = parseRecord(settings) ?? {}
  const detected = parsed.upstream_model_update_last_detected_models
  const seconds = Number(parsed.upstream_model_update_last_check_time)
  return {
    lastCheckTime:
      Number.isFinite(seconds) && seconds > 0
        ? new Date(seconds * 1000).toLocaleString()
        : '-',
    detectedModels: Array.isArray(detected)
      ? [
          ...new Set(
            detected.map((model) => String(model || '').trim()).filter(Boolean)
          ),
        ]
      : [],
  }
}
