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
import { t } from 'i18next'

export function normalizeDeploymentStatus(status: unknown) {
  return typeof status === 'string' ? status.trim().toLowerCase() : ''
}

export function formatRemainingMinutes(mins: unknown) {
  let n = Number.NaN
  if (typeof mins === 'string') {
    n = Number(mins)
  } else if (typeof mins === 'number') {
    n = mins
  }
  if (!Number.isFinite(n)) return null

  const total = Math.max(0, Math.round(n))
  const days = Math.floor(total / 1440)
  const hours = Math.floor((total % 1440) / 60)
  const minutes = total % 60

  const parts: string[] = []
  if (days > 0) parts.push(`${days}d`)
  if (hours > 0) parts.push(`${hours}h`)
  if (parts.length === 0 || minutes > 0) parts.push(`${minutes}m`)
  return parts.join(' ')
}

function parseDeploymentEnvironment(
  input?: string
): Record<string, string> | undefined {
  if (!input?.trim()) return undefined
  let parsed: unknown
  try {
    parsed = JSON.parse(input)
  } catch {
    // Parser diagnostics can include part of the submitted environment value.
    throw new Error(t('Invalid JSON format'))
  }
  if (parsed === null || typeof parsed !== 'object' || Array.isArray(parsed)) {
    throw new Error(t('JSON must be an object'))
  }
  return Object.fromEntries(
    Object.entries(parsed).map(([key, value]) => [key, String(value)])
  )
}

export function deploymentContainerOptions(values: {
  env_json?: string
  secret_env_json?: string
  entrypoint?: string
  args?: string
}) {
  const env = parseDeploymentEnvironment(values.env_json)
  const secretEnv = parseDeploymentEnvironment(values.secret_env_json)
  const split = (input?: string) =>
    input
      ?.split(' ')
      .map((word) => word.trim())
      .filter(Boolean)
  const entrypoint = split(values.entrypoint)
  const args = split(values.args)
  return {
    ...(entrypoint?.length ? { entrypoint } : {}),
    ...(args?.length ? { args } : {}),
    ...(env ? { env_variables: env } : {}),
    ...(secretEnv ? { secret_env_variables: secretEnv } : {}),
  }
}
