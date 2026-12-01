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
import { getPricing } from '@/features/pricing/api'
import type { PricingModel } from '@/features/pricing/types'
import { api } from '@/lib/api'
import { formatBillingCurrencyFromUSD } from '@/lib/currency'
import { requireServerSuccess } from '@/lib/server-error-message'

export type StudioModelKind = 'image' | 'video'

export type StudioModel = {
  name: string
  kind: StudioModelKind
  /** Account group the model is routed and priced with. */
  group: string
  description: string
  vendor: string
  /** Price of one request in USD, when the model is billed per request. */
  requestPriceUSD: number | null
}

export type StudioCatalog = {
  models: StudioModel[]
  /** Chat model used by "帮写提示词"; null hides the feature. */
  assistant: { model: string; group: string } | null
}

type AccountGroup = { name: string; ratio: number }

type AccountModels = {
  groups: AccountGroup[]
  modelsByGroup: Record<string, string[]>
}

const IMAGE_ENDPOINT = 'image-generation'
const VIDEO_ENDPOINT = 'openai-video'
const CHAT_ENDPOINT = 'openai'
/** Small, fast chat models are preferred for rewriting a prompt. */
const ASSISTANT_PREFERENCE =
  /(^|[-_.])(mini|flash|haiku|lite|nano|turbo)($|[-_.])/i

/** Groups the signed-in account may use and the models each one routes. */
async function loadAccountModels(): Promise<AccountModels> {
  const res = await api.get('/api/user/playground/bootstrap', {
    skipErrorHandler: true,
  })
  const data = requireServerSuccess(res.data)?.data as
    | { groups?: unknown; models_by_group?: unknown }
    | undefined
  const groups: AccountGroup[] = []
  if (Array.isArray(data?.groups)) {
    for (const item of data.groups as { name?: unknown; ratio?: unknown }[]) {
      if (typeof item?.name !== 'string') continue
      groups.push({
        name: item.name,
        ratio: typeof item.ratio === 'number' ? item.ratio : 1,
      })
    }
  }
  const modelsByGroup: Record<string, string[]> = {}
  const raw = (data?.models_by_group ?? {}) as Record<string, unknown>
  for (const group of groups) {
    const names = raw[group.name]
    modelsByGroup[group.name] = Array.isArray(names)
      ? names.filter((name): name is string => typeof name === 'string')
      : []
  }
  return { groups, modelsByGroup }
}

/**
 * Group a model is called with: the account's own group when it routes the
 * model, otherwise the cheapest usable group that does.
 */
function pickGroup(
  model: string,
  account: AccountModels,
  userGroup: string
): AccountGroup | null {
  let best: AccountGroup | null = null
  for (const group of account.groups) {
    if (!account.modelsByGroup[group.name].includes(model)) continue
    if (group.name === userGroup) return group
    if (!best || group.ratio < best.ratio) best = group
  }
  return best
}

/**
 * Every image and video model the signed-in account can call right now.
 * Requests use the account's session and wallet; no API key is involved.
 */
export async function loadStudioCatalog(
  userGroup: string
): Promise<StudioCatalog> {
  const [account, pricing] = await Promise.all([
    loadAccountModels(),
    getPricing().then(requireServerSuccess),
  ])
  const models: StudioModel[] = []
  const chat: { model: string; group: string }[] = []
  for (const pricingModel of (pricing.data ?? []) as PricingModel[]) {
    const endpoints = pricingModel.supported_endpoint_types ?? []
    const group = pickGroup(pricingModel.model_name, account, userGroup)
    if (!group) continue
    const kinds: StudioModelKind[] = []
    if (endpoints.includes(IMAGE_ENDPOINT)) kinds.push('image')
    if (endpoints.includes(VIDEO_ENDPOINT)) kinds.push('video')
    // Image and video models reached through an OpenAI-type channel also list
    // the chat endpoint; only a model with no media endpoint can chat.
    if (kinds.length === 0 && endpoints.includes(CHAT_ENDPOINT)) {
      chat.push({ model: pricingModel.model_name, group: group.name })
    }
    for (const kind of kinds) {
      models.push({
        name: pricingModel.model_name,
        kind,
        group: group.name,
        description: pricingModel.description ?? '',
        vendor: pricingModel.vendor_name ?? '',
        requestPriceUSD:
          pricingModel.quota_type === 1 &&
          typeof pricingModel.model_price === 'number'
            ? pricingModel.model_price * group.ratio
            : null,
      })
    }
  }
  models.sort((a, b) => a.name.localeCompare(b.name))
  chat.sort((a, b) => a.model.localeCompare(b.model))
  const assistant =
    chat.find((item) => ASSISTANT_PREFERENCE.test(item.model)) ??
    chat[0] ??
    null
  return { models, assistant }
}

/**
 * Display price for `units` requests of a model, or null when the model is
 * billed by usage and the charge is only known after it runs.
 */
export function estimateStudioCost(
  model: StudioModel | undefined,
  units: number
): string | null {
  if (!model || model.requestPriceUSD === null) return null
  return formatBillingCurrencyFromUSD(model.requestPriceUSD * units, {
    digitsLarge: 2,
    digitsSmall: 4,
    abbreviate: false,
  })
}
