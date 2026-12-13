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
import type { TFunction } from 'i18next'

import { loginMethodLabel } from '@/features/security/components/login-session-utils'
import type { PermissionResourceDef } from '@/lib/admin-permissions'
import dayjs from '@/lib/dayjs'
import { ROLE } from '@/lib/roles'

import { renderAuditContent } from '../../lib/format'
import { buildQuotaAuditOperation } from '../../lib/quota-audit-operation'
import type { LogOtherData } from '../../types'
import type { AuditLog } from '../api'

const AUDIT_ROLE_NAMES: Record<number, string> = {
  [ROLE.GUEST]: 'guest',
  [ROLE.USER]: 'user',
  5: 'user',
  [ROLE.ADMIN]: 'admin',
  [ROLE.SUPER_ADMIN]: 'root',
}

const TOKEN_AUDIT_OPERATIONS: Record<
  string,
  { labelKey: string; namedKey?: string }
> = {
  'token.create': {
    labelKey: 'Create API token',
    namedKey: 'Create API token “{{name}}”',
  },
  'token.update': {
    labelKey: 'Update API token',
    namedKey: 'Update API token “{{name}}”',
  },
  'token.status_update': {
    labelKey: 'Update API token',
    namedKey: 'Update API token “{{name}}”',
  },
  'token.delete': {
    labelKey: 'Delete API token',
    namedKey: 'Delete API token “{{name}}”',
  },
  'token.key_view': {
    labelKey: 'View API token key',
    namedKey: 'View key for API token “{{name}}”',
  },
  'token.delete_batch': { labelKey: 'Batch delete API tokens' },
  'token.key_view_batch': { labelKey: 'View API token keys in batch' },
}

export type AuditDetailField = {
  label: string
  value: unknown
  copyable?: boolean
}

export type AuditDetailOptions = {
  // Labels for stored access token scopes; omitted until they have loaded.
  scopeResources?: PermissionResourceDef[]
}

export function isAuditDetailObject(
  value: unknown
): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
}

const AUDIT_FIELD_LABELS = new Map<string, (t: TFunction) => string>([
  ['status', (t) => t('Status')],
  ['role', (t) => t('Role')],
  ['changed_fields', (t) => t('Changed Fields')],
  ['changed', (t) => t('State changed')],
  ['count', (t) => t('Count')],
  ['total', (t) => t('Total')],
  ['requested_redemption_ids', (t) => t('Requested redemption code IDs')],
  ['requested_ids', (t) => t('Requested token IDs')],
  ['returned_ids', (t) => t('Returned token IDs')],
  ['requested_ids_truncated', (t) => t('Requested token IDs truncated')],
  ['expired_time', (t) => t('Expiration Time')],
  ['remain_quota', (t) => t('Remaining quota')],
  ['unlimited_quota', (t) => t('Unlimited Quota')],
  ['model_limits_enabled', (t) => t('Model limits enabled')],
  ['model_limits', (t) => t('Model Limits')],
  ['allow_ips', (t) => t('IP Whitelist (supports CIDR)')],
  ['allow_user_quota_query', (t) => t('Allow querying user quota')],
  ['auto_groups', (t) => t('Auto Group Chain')],
  ['cross_group_retry', (t) => t('Cross-group retry')],
  ['sourceId', (t) => t('Source ID')],
  ['id', () => 'ID'],
  ['name', (t) => t('Name')],
  ['username', (t) => t('Username')],
  ['target_user_id', (t) => t('User ID')],
  ['plan_id', (t) => t('Plan ID')],
  ['plan_title', (t) => t('Plan Title')],
  ['reset_count', (t) => t('Reset Count')],
  ['user_count', (t) => t('User Count')],
  ['advance_reset_time', (t) => t('Advance next reset time')],
  ['bindingType', (t) => t('Binding Type')],
  ['from', (t) => t('Previous value')],
  ['to', (t) => t('New value')],
  ['action', (t) => t('Operation')],
  ['method', (t) => t('Authentication Method')],
  ['key', (t) => t('Key')],
  ['tag', (t) => t('Tag')],
  ['group', (t) => t('Group')],
  ['models', (t) => t('Models')],
  ['type', (t) => t('Type')],
  ['base_url', (t) => t('Base URL')],
  ['quota', (t) => t('Quota')],
  ['admin_info', (t) => t('Operator Admin')],
  ['audit_info', (t) => t('Request')],
  ['token_id', (t) => t('Token ID')],
  ['token_ref', (t) => t('Token identifier')],
  ['scopes', (t) => t('Permissions')],
  ['previous_scopes', (t) => t('Previous permissions')],
  ['expires_at', (t) => t('Expiration')],
  ['required_scope', (t) => t('Required permission')],
  ['failure_reason', (t) => t('Failure reason')],
  ['legacy', (t) => t('Legacy token')],
  ['revoked_access_tokens', (t) => t('Revoked access tokens')],
  ['verification_method', (t) => t('Verification method')],
  ['password_reset', (t) => t('Reset password')],
  ['admin_permissions_updated', (t) => t('Admin permissions updated')],
  ['provider_id', (t) => t('Provider ID')],
])

export function auditFieldLabel(key: string, t: TFunction): string {
  const label = AUDIT_FIELD_LABELS.get(key)
  return label ? label(t) : key
}

// Groups stored access token scopes by resource. Scopes missing from the
// dictionary are only counted, so a raw scope key never reaches the reader.
function describeAccessTokenScopes(
  scopes: string[],
  resources: PermissionResourceDef[] | undefined,
  t: TFunction
): unknown {
  const granted = new Set(scopes)
  if (!resources) return t('{{count}} permissions', { count: granted.size })
  const matched = new Set<string>()
  const rows: Record<string, string> = {}
  for (const resource of resources) {
    const labels: string[] = []
    for (const action of resource.actions) {
      const scope = `${resource.resource}:${action.action}`
      if (!granted.has(scope) || matched.has(scope)) continue
      matched.add(scope)
      labels.push(t(action.label_key))
    }
    if (labels.length) rows[t(resource.label_key)] = labels.join(', ')
  }
  const unavailable = granted.size - matched.size
  if (!unavailable) return rows
  const note = t('{{count}} permissions are no longer available', {
    count: unavailable,
  })
  if (!matched.size) return note
  rows[t('Other')] = note
  return rows
}

function buildTokenAuditOperation(
  action: string,
  params: Record<string, unknown>,
  success: boolean,
  t: TFunction
) {
  const operation = TOKEN_AUDIT_OPERATIONS[action]
  if (!operation) return null

  const fields: AuditDetailField[] = []
  let headline = t(operation.labelKey)
  let summary = headline
  let identifier = ''
  let description = ''

  if (operation.namedKey) {
    const name =
      typeof params.name === 'string' && params.name.trim() ? params.name : ''
    let id = ''
    if (typeof params.id === 'number' && Number.isFinite(params.id)) {
      id = String(params.id)
    } else if (typeof params.id === 'string' && params.id.trim()) {
      id = params.id
    }
    if (name) {
      headline = t(operation.namedKey, { name })
      fields.push({ label: t('Token Name'), value: name })
    }
    summary = headline
    if (id) {
      identifier = t('(ID: {{id}})', { id })
      summary = t('{{operation}} (ID: {{id}})', { operation: headline, id })
      fields.push({ label: t('Token ID'), value: id, copyable: true })
    }
    if (!name && !id) {
      headline = `${headline} · ${t('Target not recorded')}`
      summary = headline
      fields.push({ label: t('Target'), value: t('Target not recorded') })
    }
  }

  if (success && action === 'token.update') {
    const changed = params.changed_fields
    description = t('Field change details were not recorded')
    let changes = description
    if (
      Array.isArray(changed) &&
      changed.every((field) => typeof field === 'string')
    ) {
      changes = changed.length
        ? changed.map((field) => auditFieldLabel(field, t)).join(', ')
        : t('No changes')
      description = changed.length
        ? t('Changed fields: {{fields}}', { fields: changes })
        : changes
    }
    fields.push({ label: t('Changed Fields'), value: changes })
  }

  if (success && action === 'token.status_update') {
    const statuses: Record<string, string> = {
      '1': t('Enabled'),
      '2': t('Disabled'),
      '3': t('Expired'),
      '4': t('Exhausted'),
    }
    const states = [params.from, params.to].map((value) => {
      if (typeof value !== 'number' && typeof value !== 'string') return ''
      const status = String(value)
      return statuses[status] || status
    })
    if (!states[0] && !states[1]) {
      description = t('Field change details were not recorded')
    } else if (states[0] && states[0] === states[1]) {
      description = t('State unchanged: {{status}}', { status: states[0] })
    } else {
      description = `${states[0] || t('Not recorded')} → ${states[1] || t('Not recorded')}`
    }
    fields.push({ label: t('Status change'), value: description })
  }

  if (!operation.namedKey) {
    const total =
      typeof params.total === 'number' &&
      Number.isFinite(params.total) &&
      params.total >= 0
        ? params.total
        : undefined
    const processed =
      success &&
      typeof params.count === 'number' &&
      Number.isFinite(params.count) &&
      params.count >= 0
        ? params.count
        : undefined
    if (total !== undefined) {
      description = t('Requested: {{total}}', { total })
      fields.push({ label: t('Requested items'), value: total })
    }
    if (processed !== undefined) {
      if (action === 'token.delete_batch') {
        description =
          total === undefined
            ? t('Deleted: {{processed}}', { processed })
            : t('Requested: {{total}} · Deleted: {{processed}}', {
                total,
                processed,
              })
        fields.push({ label: t('Deleted tokens'), value: processed })
      } else {
        description =
          total === undefined
            ? t('Returned: {{processed}}', { processed })
            : t('Requested: {{total}} · Returned: {{processed}}', {
                total,
                processed,
              })
        fields.push({ label: t('Returned keys'), value: processed })
      }
    }
    for (const key of ['requested_ids', 'returned_ids']) {
      if (key === 'returned_ids' && !success) continue
      const ids = params[key]
      if (ids === undefined) continue
      const valid =
        Array.isArray(ids) &&
        ids.every((id) => typeof id === 'number' || typeof id === 'string')
      let value = t('Not recorded')
      if (valid) value = ids.length ? ids.join(', ') : t('None')
      fields.push({
        label: auditFieldLabel(key, t),
        value,
        copyable: valid && ids.length > 0,
      })
      if (
        key === 'requested_ids' &&
        valid &&
        params.requested_ids_truncated === true
      ) {
        const note =
          total === undefined
            ? t('Only the first {{shown}} IDs were recorded', {
                shown: ids.length,
              })
            : t(
                'Only the first {{shown}} IDs were recorded ({{total}} requested)',
                { shown: ids.length, total }
              )
        fields.push({ label: t('Note'), value: note })
      }
    }
  }

  return { headline, summary, identifier, description, fields }
}

export function buildAuditDetails(
  entry: AuditLog,
  t: TFunction,
  options: AuditDetailOptions = {}
) {
  const metadata = isAuditDetailObject(entry.other) ? entry.other : {}
  const metadataUnavailable =
    entry.other != null && !isAuditDetailObject(entry.other)
  const op = isAuditDetailObject(metadata.op) ? metadata.op : {}
  const action = typeof op.action === 'string' ? op.action : entry.action || ''
  const params = isAuditDetailObject(op.params) ? { ...op.params } : {}
  const tokenOperation = buildTokenAuditOperation(
    action,
    params,
    entry.success,
    t
  )
  const quotaOperation = buildQuotaAuditOperation(
    action,
    params,
    entry.success,
    t
  )
  const operation = tokenOperation ?? quotaOperation
  const summaryParams: NonNullable<NonNullable<LogOtherData['op']>['params']> =
    {}
  for (const [key, value] of Object.entries(params)) {
    if (
      typeof value === 'string' ||
      typeof value === 'number' ||
      typeof value === 'boolean'
    ) {
      summaryParams[key] = value
    } else if (
      Array.isArray(value) &&
      value.every((item) => typeof item === 'string')
    ) {
      summaryParams[key] = value
    }
  }
  if (typeof summaryParams.method === 'string') {
    summaryParams.method = loginMethodLabel(summaryParams.method, t)
  }
  if (
    typeof summaryParams.role === 'number' &&
    [0, 1, 5, 10, 100].includes(summaryParams.role)
  ) {
    summaryParams.role = AUDIT_ROLE_NAMES[summaryParams.role]
  }

  let fallback = t('Operation audit')
  if (entry.category === 'login') fallback = t('Login')
  if (entry.category === 'security') fallback = t('Account security')
  if (entry.category === 'access_token') fallback = t('Access Token')
  const summary =
    renderAuditContent(
      {
        op: { action, params: summaryParams },
        audit_info: {
          method: entry.method,
          route: entry.route,
          path: entry.route,
          status: entry.status,
          success: entry.success,
        },
      },
      t
    ) || (entry.content && entry.content !== action ? entry.content : fallback)
  const admin = isAuditDetailObject(metadata.admin_info)
    ? metadata.admin_info
    : {}
  const actorName =
    typeof admin.admin_username === 'string'
      ? admin.admin_username
      : entry.username
  const actorId =
    typeof admin.admin_id === 'number' || typeof admin.admin_id === 'string'
      ? admin.admin_id
      : entry.user_id
  let actor = actorName
  if (actorId) {
    actor = actorName ? `${actorName} (ID: ${actorId})` : `ID: ${actorId}`
  }
  let actorRole = ''
  if ([1, 5, 10, 100].includes(entry.actor_role)) {
    actorRole = AUDIT_ROLE_NAMES[entry.actor_role]
  }
  const authMethod =
    entry.auth_method ||
    (typeof admin.auth_method === 'string' ? admin.auth_method : '')
  let authentication = authMethod
  if (authMethod === 'session') authentication = t('Session')
  else if (authMethod === 'access_token') authentication = t('Access Token')
  else if (authMethod) authentication = loginMethodLabel(authMethod, t)

  let targetName = ''
  if (typeof params.name === 'string') targetName = params.name
  else if (typeof params.username === 'string') targetName = params.username
  const targetId =
    typeof params.id === 'number' || typeof params.id === 'string'
      ? params.id
      : undefined
  let target = targetName
  if (targetId !== undefined) {
    target = targetName ? `${targetName} (ID: ${targetId})` : `ID: ${targetId}`
  }
  if (target) {
    delete params.id
    delete params.name
    delete params.username
  }

  const fields: AuditDetailField[] = []
  if (
    Array.isArray(params.changed_fields) &&
    params.changed_fields.every((field) => typeof field === 'string')
  ) {
    let changes = t('Field change details were not recorded')
    if (params.changed_fields.length) {
      changes = params.changed_fields
        .map((field) => auditFieldLabel(field, t))
        .join(', ')
    }
    fields.push({
      label: t('Changed Fields'),
      value: changes,
    })
    delete params.changed_fields
  }
  if (action.startsWith('channel.') && typeof params.status === 'number') {
    if (params.status === 1) params.status = t('Enabled')
    else if (params.status === 2) params.status = t('Disabled')
    else if (params.status === 3) params.status = t('Auto Disabled')
  }
  if (
    typeof params.role === 'number' &&
    [0, 1, 5, 10, 100].includes(params.role)
  ) {
    params.role = AUDIT_ROLE_NAMES[params.role]
  }
  if (typeof params.method === 'string') {
    params.method = loginMethodLabel(params.method, t)
  }
  if (typeof params.verification_method === 'string') {
    params.verification_method = loginMethodLabel(params.verification_method, t)
  }
  for (const key of ['scopes', 'previous_scopes']) {
    const scopes = params[key]
    if (
      !Array.isArray(scopes) ||
      !scopes.every((scope) => typeof scope === 'string')
    ) {
      continue
    }
    fields.push({
      label: auditFieldLabel(key, t),
      value: describeAccessTokenScopes(scopes, options.scopeResources, t),
    })
    delete params[key]
  }
  if (typeof params.expires_at === 'number') {
    fields.push({
      label: t('Expiration'),
      value: params.expires_at
        ? dayjs.unix(params.expires_at).format('YYYY-MM-DD HH:mm:ss')
        : t('Never expires'),
    })
    delete params.expires_at
  }
  if (
    entry.category === 'access_token' &&
    typeof params.failure_reason === 'string'
  ) {
    const reasons: Record<string, string> = {
      expired: t('Access token expired'),
      scope_denied: t('The access token lacks the required permission'),
      route_undeclared: t('Access tokens cannot use this feature'),
      session_required: t('This feature requires signing in to the dashboard'),
    }
    params.failure_reason =
      reasons[params.failure_reason] ?? params.failure_reason
  }
  if (
    action === 'channel.status_update_batch' &&
    typeof params.count === 'number' &&
    typeof params.total === 'number'
  ) {
    fields.push({
      label: t('Changed / Total'),
      value: `${params.count} / ${params.total}`,
    })
    delete params.count
    delete params.total
  }
  for (const [key, value] of Object.entries(params)) {
    fields.push({ label: auditFieldLabel(key, t), value })
  }
  if (
    typeof metadata.login_method === 'string' &&
    params.method === undefined
  ) {
    fields.push({
      label: t('Login Method'),
      value: loginMethodLabel(metadata.login_method, t),
    })
  }

  const extra = { ...metadata }
  delete extra.op
  delete extra.admin_info
  delete extra.audit_info
  delete extra.login_method
  delete extra.user_agent
  const adminExtra = { ...admin }
  for (const key of [
    'admin_id',
    'admin_username',
    'admin_role',
    'auth_method',
  ]) {
    delete adminExtra[key]
  }
  if (Object.keys(adminExtra).length) extra.admin_info = adminExtra
  if (isAuditDetailObject(metadata.audit_info)) {
    const auditExtra = { ...metadata.audit_info }
    for (const key of ['method', 'route', 'path', 'status', 'success']) {
      delete auditExtra[key]
    }
    if (Object.keys(auditExtra).length) extra.audit_info = auditExtra
  }
  return {
    summary: operation?.summary ?? summary,
    tokenOperation,
    quotaOperation,
    operation,
    actor,
    actorRole,
    target,
    authentication,
    fields,
    extra,
    metadataUnavailable,
  }
}
