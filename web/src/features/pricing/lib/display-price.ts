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
import type { PricingModel } from '../types'
import type { ParsedTier, ParsedTaskTier } from './billing-expr'

const tokenFields = {
  input: 'inputPrice',
  output: 'outputPrice',
  cache_read: 'cacheReadPrice',
  cache_write: 'cacheCreatePrice',
  cache_write_1h: 'cacheCreate1hPrice',
  cache_write_12h: 'cacheCreate12hPrice',
  image_input: 'imagePrice',
  image_output: 'imageOutputPrice',
  image_cache_read: 'imageCachePrice',
  audio_input: 'audioInputPrice',
  audio_output: 'audioOutputPrice',
}

/** One quote represents one tariff. Never combine the cheapest fields of different tiers. */
export function displayPriceTier(
  model: PricingModel
): ParsedTier | ParsedTaskTier | null {
  const quote = model.display_price
  const base = quote?.base
  if (
    !quote ||
    !base ||
    !Object.values(base).every((n) => Number.isFinite(n) && n >= 0)
  ) {
    return null
  }
  const common = { label: quote.condition || '', conditions: [] }
  switch (quote.kind) {
    case 'token': {
      const prices = Object.entries(tokenFields)
        .filter(([key]) => base[key] != null)
        .map(([key, field]) => [field, base[key]])
      return prices.length
        ? { ...common, billingUnit: 'token', ...Object.fromEntries(prices) }
        : null
    }
    case 'call':
      return base.call != null
        ? { ...common, billingUnit: 'request', fixedPrice: base.call }
        : null
    case 'second': {
      const unitPrices: Record<string, number> = {}
      if (base.second != null) unitPrices.seconds = base.second
      if (base.input_video_second != null) {
        unitPrices.input_video_seconds = base.input_video_second
      }
      return Object.keys(unitPrices).length
        ? { ...common, constant: 0, unitPrices }
        : null
    }
    default:
      return null
  }
}

export function callPrice(model: PricingModel) {
  return model.display_price?.kind === 'call'
    ? model.display_price.base?.call
    : model.model_price
}
