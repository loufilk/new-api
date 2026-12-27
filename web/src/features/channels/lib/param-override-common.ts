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
export type OverrideObject = Record<string, unknown>

export type CommonOverrideKey =
  | 'temperature'
  | 'top_p'
  | 'max_tokens'
  | 'reasoning_effort'

export const REASONING_EFFORTS = ['low', 'medium', 'high'] as const

/** The override as an object, or null when the text is not one. */
export function parseOverride(text: string): OverrideObject | null {
  const trimmed = text.trim()
  if (!trimmed) return {}
  try {
    const parsed: unknown = JSON.parse(trimmed)
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      return parsed as OverrideObject
    }
  } catch {
    return null
  }
  return null
}

/** Sets one plain parameter, or removes it when the value is undefined. */
export function withCommonOverride(
  text: string,
  key: CommonOverrideKey,
  value: number | string | undefined
): string {
  const current = parseOverride(text)
  if (!current) return text
  const next = { ...current }
  if (value === undefined) delete next[key]
  else next[key] = value
  if (Object.keys(next).length === 0) return ''
  return JSON.stringify(next, null, 2)
}

/** The plain parameters that sit next to a list of rules. */
export function plainOverrides(override: OverrideObject): OverrideObject {
  return Object.fromEntries(
    Object.entries(override).filter(([key]) => key !== 'operations')
  )
}

/** Puts the plain parameters back in front of the rules the editor produced. */
export function mergePlainOverrides(
  plain: OverrideObject,
  rulesJson: string
): string {
  if (Object.keys(plain).length === 0) return rulesJson
  const rules = rulesJson ? (JSON.parse(rulesJson) as OverrideObject) : {}
  return JSON.stringify({ ...plain, ...rules }, null, 2)
}

export function hasOtherOverrides(override: OverrideObject | null): boolean {
  if (!override) return true
  const common = new Set<string>([
    'temperature',
    'top_p',
    'max_tokens',
    'reasoning_effort',
  ])
  return Object.keys(override).some((key) => !common.has(key))
}
