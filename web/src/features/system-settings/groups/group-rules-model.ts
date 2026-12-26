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
import { safeJsonParse } from '../utils/json-parser'

export type GroupRulesOptions = {
  GroupGroupRatio: string
  'group_ratio_setting.group_special_usable_group': string
  AutoGroups: string
  MaxTokenAutoGroups: string
}

export type GroupRulesDraft = {
  rates: { id: string; user: string; group: string; ratio: string }[]
  /** text is the description older rules carry; it is kept as it was. */
  visibility: {
    id: string
    user: string
    group: string
    visible: boolean
    text: string
  }[]
  auto: string[]
  maxAuto: string
}

type Nested<T> = Record<string, Record<string, T>>

function parse<T>(raw: string, fallback: T): T {
  return safeJsonParse<T>(raw, { fallback, silent: true })
}

export function parseRules(options: GroupRulesOptions): GroupRulesDraft {
  const rates = parse<Nested<number>>(options.GroupGroupRatio, {})
  const visibility = parse<Nested<string>>(
    options['group_ratio_setting.group_special_usable_group'],
    {}
  )
  return {
    rates: Object.entries(rates).flatMap(([user, rules]) =>
      Object.entries(rules).map(([group, ratio]) => ({
        id: `${user}\n${group}`,
        user,
        group,
        ratio: String(ratio),
      }))
    ),
    visibility: Object.entries(visibility).flatMap(([user, rules]) =>
      Object.entries(rules).map(([key, text]) => ({
        id: `${user}\n${key}`,
        user,
        group: key.replace(/^[+-]:/, ''),
        visible: !key.startsWith('-:'),
        text: String(text),
      }))
    ),
    auto: parse<string[]>(options.AutoGroups, []),
    maxAuto: options.MaxTokenAutoGroups,
  }
}

export function serializeRules(draft: GroupRulesDraft): GroupRulesOptions {
  const rates: Nested<number> = {}
  for (const { user, group, ratio } of draft.rates) {
    rates[user] = { ...rates[user], [group]: Number(ratio) }
  }
  const visibility: Nested<string> = {}
  for (const { user, group, visible, text } of draft.visibility) {
    visibility[user] = {
      ...visibility[user],
      [`${visible ? '+' : '-'}:${group}`]: visible ? text || group : 'remove',
    }
  }
  return {
    GroupGroupRatio: JSON.stringify(rates),
    'group_ratio_setting.group_special_usable_group':
      JSON.stringify(visibility),
    AutoGroups: JSON.stringify(draft.auto),
    MaxTokenAutoGroups: draft.maxAuto.trim(),
  }
}

export function hasInvalidRules(draft: GroupRulesDraft): boolean {
  const incomplete = [...draft.rates, ...draft.visibility].some(
    ({ user, group }) => !user || !group
  )
  const badRate = draft.rates.some(
    ({ ratio }) =>
      ratio.trim() === '' || !(Number(ratio) >= 0 && Number(ratio) <= 10000)
  )
  const repeated = [draft.rates, draft.visibility].some(
    (rules) =>
      new Set(rules.map(({ user, group }) => `${user}\n${group}`)).size !==
      rules.length
  )
  const max = Number(draft.maxAuto)
  return incomplete || badRate || repeated || !Number.isInteger(max) || max < 1
}
