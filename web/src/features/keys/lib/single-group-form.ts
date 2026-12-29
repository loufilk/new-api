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
import { Address4, Address6 } from 'ip-address'

import type {
  ApiKey,
  ApiKeyFormData,
  ApiKeyGroupRoute,
  ApiKeyUpdateData,
} from '../types'
import {
  draftFromGroupRoutes,
  EMPTY_MULTI_GROUP,
  type MultiGroupDraft,
} from './multi-group'

const daySeconds = 86_400

export type FixedKeyValues = {
  name: string
  group: string
  /** The key uses `multi` instead of `group`. */
  multiple: boolean
  multi: MultiGroupDraft
  dailyQuota: string
  autoTransfer: boolean
  quota: string
  days: string
  modelLimited: boolean
  models: string[]
  ips: string
  allowUserQuotaQuery: boolean
}

export function isMultiGroupApiKey(key: ApiKey) {
  return !!key.group_routes?.length
}

export function isLegacyApiKey(key: ApiKey) {
  if (isMultiGroupApiKey(key)) return false
  return !key.group || key.group === 'auto' || key.smart_routing === true
}

export function initialKeyValues(
  key: ApiKey | undefined,
  quotaPerUSD: number,
  nowSeconds: number
): FixedKeyValues {
  const multiple = !!key && isMultiGroupApiKey(key)
  return {
    name: key?.name ?? '',
    group: key && !multiple && !isLegacyApiKey(key) ? (key.group ?? '') : '',
    multiple,
    multi: multiple
      ? draftFromGroupRoutes(key.group_routes ?? [])
      : EMPTY_MULTI_GROUP,
    dailyQuota: key?.daily_quota ? String(key.daily_quota / quotaPerUSD) : '',
    autoTransfer: key?.auto_transfer ?? false,
    quota:
      key && !key.unlimited_quota ? String(key.remain_quota / quotaPerUSD) : '',
    days:
      key && key.expired_time !== -1
        ? String(
            Math.max(0, Math.ceil((key.expired_time - nowSeconds) / daySeconds))
          )
        : '',
    modelLimited: key?.model_limits_enabled ?? false,
    models: key?.model_limits?.split(',').filter(Boolean) ?? [],
    ips: key?.allow_ips ?? '',
    allowUserQuotaQuery: key?.allow_user_quota_query ?? true,
  }
}

export function quotaUnits(raw: string, quotaPerUSD: number) {
  if (!raw.trim()) return 0
  if (!/^(?:\d+(?:\.\d*)?|\.\d+)$/.test(raw.trim())) return Number.NaN
  const amount = Number(raw)
  const units = Math.round(amount * quotaPerUSD)
  return amount <= 1_000_000_000 && Number.isSafeInteger(units)
    ? units
    : Number.NaN
}

export function expirySeconds(raw: string, nowSeconds: number) {
  if (!raw.trim()) return -1
  if (!/^\d+$/.test(raw.trim())) return Number.NaN
  const days = Number(raw)
  const expiry = nowSeconds + days * daySeconds
  return days > 0 && Number.isSafeInteger(expiry) && expiry <= 253_402_300_799
    ? expiry
    : Number.NaN
}

export function parseKeyIpAllowlist(raw: string): string | undefined {
  if (!raw.trim()) return ''
  const entries = raw
    .split(/[\r\n,]+/)
    .map((ip) => ip.trim())
    .filter(Boolean)
  if (
    !entries.length ||
    entries.some(
      (ip) =>
        ip.includes('%') || (!Address4.isValid(ip) && !Address6.isValid(ip))
    )
  ) {
    return undefined
  }
  // Server stores one address/network per line. Preserve unchanged legacy text
  // on sparse edits, but normalize new or changed input to that exact format.
  return [...new Set(entries)].join('\n')
}

/**
 * Whether the edit changes which groups the key uses. `multi` is replaced, never
 * changed in place, so an untouched assignment is the same object.
 */
export function changesRouting(
  values: FixedKeyValues,
  original: FixedKeyValues
) {
  if (values.multiple !== original.multiple) return true
  return values.multiple
    ? values.multi !== original.multi
    : values.group !== original.group
}

/** `routes` is the assignment of a key with several groups. */
export function createFixedKeyPayload(
  values: FixedKeyValues,
  quotaPerUSD: number,
  nowSeconds: number,
  routes?: ApiKeyGroupRoute[]
): ApiKeyFormData {
  return {
    name: values.name.trim(),
    ...(routes
      ? { routing_strategy: 'per_model', group_routes: routes }
      : { group: values.group }),
    ...(values.dailyQuota.trim()
      ? { daily_quota: quotaUnits(values.dailyQuota, quotaPerUSD) }
      : {}),
    ...(values.autoTransfer && !routes ? { auto_transfer: true } : {}),
    remain_quota: quotaUnits(values.quota, quotaPerUSD),
    unlimited_quota: values.quota.trim() === '',
    expired_time: expirySeconds(values.days, nowSeconds),
    // The assignment already says which models the key may use.
    model_limits_enabled: !routes && values.modelLimited,
    model_limits: routes ? '' : values.models.join(','),
    allow_ips: parseKeyIpAllowlist(values.ips) ?? values.ips.trim(),
    allow_user_quota_query: values.allowUserQuotaQuery,
  }
}

export function updateFixedKeyPayload(
  key: ApiKey,
  values: FixedKeyValues,
  original: FixedKeyValues,
  quotaPerUSD: number,
  nowSeconds: number,
  routes?: ApiKeyGroupRoute[]
): ApiKeyUpdateData {
  const payload: ApiKeyUpdateData = {
    id: key.id,
    expected_version: key.settings_version,
  }
  if (values.name !== original.name) payload.name = values.name.trim()
  // No-op edits don't rewrite routing, recredit a balance or extend expiry.
  if (routes) {
    payload.routing_strategy = 'per_model'
    payload.group_routes = routes
    if (key.model_limits_enabled) payload.model_limits_enabled = false
    if (key.auto_transfer) payload.auto_transfer = false
  } else if (!values.multiple && values.group) {
    if (changesRouting(values, original)) payload.group = values.group
  }
  if (values.dailyQuota !== original.dailyQuota) {
    payload.daily_quota = quotaUnits(values.dailyQuota, quotaPerUSD)
  }
  if (!values.multiple && values.autoTransfer !== original.autoTransfer) {
    payload.auto_transfer = values.autoTransfer
  }
  if (values.quota !== original.quota) {
    payload.unlimited_quota = values.quota.trim() === ''
    if (!payload.unlimited_quota) {
      payload.remain_quota = quotaUnits(values.quota, quotaPerUSD)
    }
  }
  if (values.days !== original.days) {
    payload.expired_time = expirySeconds(values.days, nowSeconds)
  }
  if (!values.multiple && values.modelLimited !== original.modelLimited) {
    payload.model_limits_enabled = values.modelLimited
  }
  if (
    !values.multiple &&
    values.models.join(',') !== original.models.join(',')
  ) {
    payload.model_limits = values.models.join(',')
  }
  if (values.ips !== original.ips) {
    payload.allow_ips = parseKeyIpAllowlist(values.ips) ?? values.ips.trim()
  }
  if (values.allowUserQuotaQuery !== original.allowUserQuotaQuery) {
    payload.allow_user_quota_query = values.allowUserQuotaQuery
  }
  return payload
}
