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
import { expect, test } from 'vitest'

import {
  getDynamicPricingSummary,
  getDynamicPricingTiers,
} from '../lib/dynamic-price'
import { getMarketPriceModel } from '../lib/market-groups'
import { getDisplayGroupRatio } from '../lib/model-helpers'
import { isCatalogPriceUnavailable } from '../lib/plugin-pricing'
import { calculateTokenPrice } from '../lib/price'
import type { PricingModel } from '../types'

const quote = {
  kind: 'token' as const,
  base: { input: 2, output: 10, cache_read: 0.1, cache_write_12h: 5 },
  lowest_ratio: 0.25,
  from: true,
  condition: 'standard',
}
const model: PricingModel = {
  id: 1,
  model_name: 'qa-priced',
  quota_type: 0,
  model_ratio: 7,
  completion_ratio: 2,
  enable_groups: ['fast', 'limited'],
  group_ratio: { fast: 0.5, limited: 0.25 },
  display_price: quote,
}

test('the quote uses the viewer minimum once and respects selected groups and narrower platforms', () => {
  const scoped = { ...model, group_ratio: { fast: 0.5, limited: 0.75 } }
  expect(getDisplayGroupRatio(scoped)).toBe(0.25)
  expect(getDisplayGroupRatio(scoped, 'fast')).toBe(0.5)
  expect(
    getDisplayGroupRatio(getMarketPriceModel(scoped, new Set(['limited'])))
  ).toBe(0.75)
  expect(calculateTokenPrice(model, 'input', 0.25)).toBe(0.5)
  expect(calculateTokenPrice(model, 'output', 0.5)).toBe(5)
  expect(calculateTokenPrice(model, 'cache', 0.25)).toBe(0.025)
})

test('opaque tier formulas render a single coherent server tier including cache prices', () => {
  const opaque = {
    ...model,
    billing_mode: 'tiered_expr',
    billing_expr: 'future_rule(param("service_tier"))',
  }
  const summary = getDynamicPricingSummary(opaque, {
    tokenUnit: 'M',
    groupRatioMultiplier: 0.25,
  })
  expect(summary?.isSpecialExpression).toBe(false)
  expect(summary?.tier?.label).toBe('standard')
  expect(summary?.from).toBe(true)
  expect(summary?.entries.map((e) => e.value)).toEqual([2, 10, 0.1, 5])
  expect(getDynamicPricingTiers(opaque)[0]).toMatchObject({
    inputPrice: 2,
    outputPrice: 10,
    cacheCreate12hPrice: 5,
  })
})
test('headlines pick the server tier but details retain all parsed tiers', () => {
  const tiered = {
    ...model,
    billing_mode: 'tiered_expr',
    billing_expr:
      'p > 100 ? tier("expensive",p*8+c*20) : tier("standard",p*2+c*10)',
  }
  expect(
    getDynamicPricingSummary(tiered, { tokenUnit: 'M' })?.tier?.label
  ).toBe('standard')
  expect(getDynamicPricingTiers(tiered).map((t) => t.label)).toEqual([
    'expensive',
    'standard',
  ])
})
test('missing prices differ from explicitly free and non-linear quotes', () => {
  expect(isCatalogPriceUnavailable({ ...model, display_price: null })).toBe(
    true
  )
  expect(
    isCatalogPriceUnavailable({ ...model, display_price: undefined })
  ).toBe(false)
  expect(
    getDynamicPricingSummary(
      {
        ...model,
        billing_mode: 'tiered_expr',
        billing_expr: 'complex_rule()',
        display_price: { ...quote, kind: 'rule', base: null },
      },
      { tokenUnit: 'M' }
    )?.entries
  ).toHaveLength(0)
  const free = {
    ...model,
    billing_mode: 'tiered_expr',
    billing_expr: 'complex_rule()',
    display_price: { ...quote, kind: 'call' as const, base: { call: 0 } },
  }
  expect(
    getDynamicPricingSummary(free, { tokenUnit: 'M' })?.primaryEntries[0].value
  ).toBe(0)
})
test('video prices keep distinct generation and input seconds', () => {
  const video = {
    ...model,
    billing_mode: 'tiered_expr',
    billing_expr: 'complex_rule()',
    billing_usage_schema: {
      seconds: { type: 'number' as const, unit: 'second' as const },
      input_video_seconds: { type: 'number' as const, unit: 'second' as const },
    },
    display_price: {
      ...quote,
      kind: 'second' as const,
      base: { second: 0.35, input_video_second: 0.2 },
    },
  }
  const entries =
    getDynamicPricingSummary(video, { tokenUnit: 'M' })?.primaryEntries ?? []
  expect(Object.fromEntries(entries.map((e) => [e.field, e.value]))).toEqual({
    seconds: 0.35,
    input_video_seconds: 0.2,
  })
})
