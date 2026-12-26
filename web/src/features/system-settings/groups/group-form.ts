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
import { z } from 'zod'

import type { AccountChoice } from './account-picker'
import type { GroupSettings, PublicLine } from './api'

const maxRate = 10000

function rateField(t: TFunction, optional = false) {
  return z.string().refine(
    (value) => {
      const text = value.trim()
      if (text === '') return optional
      return Number.isFinite(Number(text)) && isGroupRate(Number(text))
    },
    { message: t('Enter a number from 0 to 10000.') }
  )
}

export function isGroupRate(value: number) {
  return value >= 0 && value <= maxRate
}

export function createGroupSchema(
  t: TFunction,
  options: { takenIds: readonly string[]; creating: boolean }
) {
  return z
    .object({
      name: z.string(),
      label: z.string().max(64),
      description: z.string().max(240),
      ratio: rateField(t),
      topup_ratio: rateField(t, true),
      access: z.enum(['everyone', 'granted', 'assigned']),
      platform: z.string(),
      icon: z.string(),
      sort_order: z
        .number({ message: t('Enter a whole number from -10000 to 10000.') })
        .int(t('Enter a whole number from -10000 to 10000.'))
        .min(-10000)
        .max(10000),
      badges: z.array(z.string()),
      visitors: z.boolean(),
      visitor_name: z.string().max(64),
      visitor_model: z.string().max(128),
      publish_health: z.boolean(),
      accounts: z.array(z.object({ id: z.number(), username: z.string() })),
    })
    .superRefine((value, context) => {
      const issue = (path: string, message: string) =>
        context.addIssue({ code: 'custom', path: [path], message })
      if (options.creating) {
        const problem = groupIdProblem(value.name, options.takenIds, t)
        if (problem) issue('name', problem)
      }
      if (value.access === 'everyone' && value.visitors) {
        const name = value.visitor_name.trim().toLowerCase()
        if (!name) issue('visitor_name', t('Enter a public name.'))
        else if (options.takenIds.some((id) => id.toLowerCase() === name)) {
          issue(
            'visitor_name',
            t('Visitors must not see a group ID. Use a different name.')
          )
        }
      }
    })
}

export type GroupFormValues = z.infer<ReturnType<typeof createGroupSchema>>

export function groupIdProblem(
  name: string,
  takenIds: readonly string[],
  t: TFunction
): string | null {
  if (!name.trim()) return t('Enter a group ID.')
  if (
    name !== name.trim() ||
    name.length > 64 ||
    /[,\p{Cc}]/u.test(name) ||
    /^[+-]:/.test(name) ||
    name === 'auto' ||
    name === 'all'
  ) {
    return t(
      'Use up to 64 characters without commas or surrounding spaces. "auto" and "all" are reserved.'
    )
  }
  return takenIds.includes(name)
    ? t('A group with this ID already exists.')
    : null
}

export function toFormValues(
  group: GroupSettings | undefined,
  line: PublicLine | undefined,
  accounts: AccountChoice[]
): GroupFormValues {
  return {
    name: group?.name ?? '',
    label: group?.label ?? '',
    description: group?.description ?? '',
    ratio: String(group?.ratio ?? 1),
    topup_ratio: String(group?.topup_ratio ?? ''),
    access: group?.access ?? 'everyone',
    platform: group?.platform ?? '',
    icon: group?.icon ?? '',
    sort_order: group?.sort_order ?? 0,
    badges: group?.badges ?? [],
    visitors: Boolean(line),
    visitor_name: line?.label ?? '',
    visitor_model: line?.representative_model ?? '',
    publish_health: line?.publish_health ?? false,
    accounts,
  }
}

export function toGroupSettings(values: GroupFormValues): GroupSettings {
  const topup = values.topup_ratio.trim()
  return {
    name: values.name,
    ratio: Number(values.ratio),
    topup_ratio: topup === '' ? null : Number(topup),
    access: values.access,
    label: values.label.trim(),
    description: values.description.trim(),
    platform: values.platform,
    icon: values.icon,
    sort_order: values.sort_order,
    badges: values.badges as GroupSettings['badges'],
  }
}

/** The visitor listing follows the group's own order and badges. */
export function toPublicLine(values: GroupFormValues): PublicLine | undefined {
  if (values.access !== 'everyone' || !values.visitors) return undefined
  const model = values.visitor_model.trim()
  return {
    label: values.visitor_name.trim(),
    sort_order: values.sort_order,
    badges: values.badges as PublicLine['badges'],
    representative_model: model,
    publish_health: values.publish_health && model !== '',
  }
}
