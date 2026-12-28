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
import { describe, expect, test } from 'vitest'

import { normalizeSortOption, SORT_OPTIONS } from '../constants'
import { filterAndSortModels, sortModels } from '../lib/filters'
import type { ModelOrder, PricingModel } from '../types'

function pricingModel(
  modelName: string,
  overrides: Partial<PricingModel>
): PricingModel {
  return {
    id: 1,
    model_name: modelName,
    quota_type: 0,
    model_ratio: 1,
    completion_ratio: 1,
    enable_groups: ['default'],
    ...overrides,
  }
}

const models = [
  pricingModel('legacy-ratio', { model_ratio: 1, completion_ratio: 4 }),
  pricingModel('legacy-per-call', { quota_type: 1, model_price: 0.05 }),
  pricingModel('expr-tokens', {
    billing_mode: 'tiered_expr',
    billing_expr: 'tier("base", p * 1 + c * 10)',
  }),
  pricingModel('expr-long-context', {
    billing_mode: 'tiered_expr',
    billing_expr:
      'len <= 200000 ? tier("standard", p * 3 + c * 15) : tier("long", p * 6 + c * 22.5)',
  }),
  pricingModel('expr-input-only', {
    billing_mode: 'tiered_expr',
    billing_expr: 'tier("base", p * 0.1)',
  }),
  pricingModel('expr-fixed', {
    billing_mode: 'tiered_expr',
    billing_expr: 'tier("request", fixed(0.02))',
  }),
  pricingModel('expr-task', {
    billing_mode: 'tiered_expr',
    billing_expr: 'tier("base", u("seconds") * 0.1)',
    billing_usage_schema: { seconds: { type: 'number', unit: 'second' } },
    billing_usage_examples: [{ label: '5s', facts: { seconds: 5 } }],
  }),
]

describe('price sorting', () => {
  test.each([
    [
      SORT_OPTIONS.INPUT_PRICE_LOW,
      [
        'expr-input-only',
        'expr-tokens',
        'legacy-ratio',
        'expr-long-context',
        'legacy-per-call',
        'expr-fixed',
        'expr-task',
      ],
    ],
    [
      SORT_OPTIONS.INPUT_PRICE_HIGH,
      [
        'expr-long-context',
        'legacy-ratio',
        'expr-tokens',
        'expr-input-only',
        'legacy-per-call',
        'expr-fixed',
        'expr-task',
      ],
    ],
    [
      SORT_OPTIONS.OUTPUT_PRICE_LOW,
      [
        'legacy-ratio',
        'expr-tokens',
        'expr-long-context',
        'legacy-per-call',
        'expr-input-only',
        'expr-fixed',
        'expr-task',
      ],
    ],
    [
      SORT_OPTIONS.REQUEST_PRICE_HIGH,
      [
        'expr-task',
        'legacy-per-call',
        'expr-fixed',
        'legacy-ratio',
        'expr-tokens',
        'expr-long-context',
        'expr-input-only',
      ],
    ],
  ])(
    '%s compares base prices across legacy and expression billing and keeps unpriced models last',
    (sortBy, expected) => {
      expect(sortModels(models, sortBy).map((m) => m.model_name)).toEqual(
        expected
      )
    }
  )
})

describe('sort compatibility and unavailable prices', () => {
  test('puts unquoted ordinary and redacted provider-only prices last in either direction', () => {
    const entries = [
      pricingModel('withheld', {
        billing_variants_present: true,
        model_ratio: 0,
      }),
      pricingModel('unset', {
        ordinary_price_available: false,
        model_ratio: 999,
      }),
      pricingModel('visible', {
        ordinary_price_available: true,
        model_ratio: 1,
      }),
    ]
    for (const sortBy of [
      SORT_OPTIONS.INPUT_PRICE_LOW,
      SORT_OPTIONS.INPUT_PRICE_HIGH,
    ]) {
      expect(sortModels(entries, sortBy).map((m) => m.model_name)).toEqual([
        'visible',
        'withheld',
        'unset',
      ])
    }
  })

  test.each([
    ['price-low', SORT_OPTIONS.INPUT_PRICE_LOW],
    ['price-high', SORT_OPTIONS.INPUT_PRICE_HIGH],
    [undefined, SORT_OPTIONS.RECOMMENDED],
    ['unknown-old-value', SORT_OPTIONS.RECOMMENDED],
    [SORT_OPTIONS.OUTPUT_PRICE_HIGH, SORT_OPTIONS.OUTPUT_PRICE_HIGH],
  ])('normalizes persisted sort %s', (value, expected) => {
    expect(normalizeSortOption(value)).toBe(expected)
  })

  test.each([
    ['price-low', ['cheap', 'expensive']],
    ['price-high', ['expensive', 'cheap']],
    ['unknown-old-value', ['cheap', 'expensive']],
  ])(
    'handles old URLs and unknown sorting directly: %s',
    (sortBy, expected) => {
      const values = [
        pricingModel('expensive', { model_ratio: 5 }),
        pricingModel('cheap', { model_ratio: 1 }),
      ]
      expect(sortModels(values, sortBy).map((m) => m.model_name)).toEqual(
        expected
      )
    }
  )

  test.each([
    SORT_OPTIONS.INPUT_PRICE_LOW,
    SORT_OPTIONS.INPUT_PRICE_HIGH,
    SORT_OPTIONS.OUTPUT_PRICE_LOW,
    SORT_OPTIONS.OUTPUT_PRICE_HIGH,
    SORT_OPTIONS.REQUEST_PRICE_LOW,
    SORT_OPTIONS.REQUEST_PRICE_HIGH,
  ])(
    '%s keeps missing, null, negative and non-finite prices last, not free',
    (sortBy) => {
      const request = sortBy.startsWith('request')
      const output = sortBy.startsWith('output')
      let field = 'model_ratio'
      if (request) field = 'model_price'
      else if (output) field = 'completion_ratio'
      const make = (name: string, value: number | null | undefined) =>
        pricingModel(name, {
          quota_type: request ? 1 : 0,
          [field]: value,
        } as Partial<PricingModel>)
      const invalid = [
        make('missing', undefined),
        make('null', null),
        make('nan', Number.NaN),
        make('infinite', Infinity),
        make('negative', -1),
      ]
      const values = [...invalid, make('free', 0), make('paid', 2)]
      const priced = sortBy.endsWith('high')
        ? ['paid', 'free']
        : ['free', 'paid']
      expect(sortModels(values, sortBy).map((m) => m.model_name)).toEqual([
        ...priced,
        ...invalid.map((m) => m.model_name),
      ])
    }
  )
})

test('sorts a plugin model by the token price its ordinary requests pay', () => {
  // Ratio 0.25 is $0.5 / 1M input tokens; the plugin has no price.
  const dualUse = pricingModel('dual-use', {
    model_ratio: 0.25,
    completion_ratio: 4,
    billing_usage_schema: { seconds: { type: 'number', unit: 'second' } },
    ordinary_pricing: true,
    billing_plugin_variants: [
      {
        plugin_key: 'alpha',
        plugin_name: 'Alpha',
        billing_mode: 'tiered_expr',
        billing_expr: '',
        billing_usage_schema: { seconds: { type: 'number', unit: 'second' } },
      },
    ],
  })
  expect(
    sortModels([...models, dualUse], SORT_OPTIONS.INPUT_PRICE_LOW).map(
      (m) => m.model_name
    )
  ).toEqual([
    'expr-input-only',
    'dual-use',
    'expr-tokens',
    'legacy-ratio',
    'expr-long-context',
    'legacy-per-call',
    'expr-fixed',
    'expr-task',
  ])
})

test('sort uses the displayed group multiplier, including free groups and active time tiers', () => {
  const groups = {
    enable_groups: ['standard', 'free'],
    group_ratio: { standard: 2, free: 0 },
  }
  const values = [
    pricingModel('plain', { model_ratio: 0.5 }),
    pricingModel('timed', {
      ...groups,
      billing_mode: 'tiered_expr',
      billing_expr:
        'hour("UTC") < 12 ? tier("morning", p * 0.1) : tier("late", p * 8)',
    }),
  ]
  const order = (group: string, hour: string) =>
    sortModels(
      values,
      SORT_OPTIONS.INPUT_PRICE_LOW,
      group,
      new Date(`2026-11-20T${hour}:00:00Z`)
    ).map((m) => m.model_name)
  expect(order('standard', '09')).toEqual(['timed', 'plain'])
  expect(order('standard', '15')).toEqual(['plain', 'timed'])
  expect(order('all', '15')).toEqual(['timed', 'plain'])
})

test('uses the server order for authorized models only and falls back to name when it is absent', () => {
  const visible = ['beta', 'alpha', 'delta'].map((name) =>
    pricingModel(name, {})
  )
  const modelOrder: ModelOrder = {
    recommended: ['delta', 'not-in-view', 'beta'],
    requests: ['beta', 'delta'],
    tokens: ['alpha', 'delta'],
  }
  const ordered = (sortBy: string, order?: ModelOrder) =>
    filterAndSortModels(visible, {
      search: '',
      group: 'all',
      endpointType: 'all',
      quotaType: 'all',
      sortBy,
      modelOrder: order,
    }).map((model) => model.model_name)
  expect(ordered(SORT_OPTIONS.RECOMMENDED, modelOrder)).toEqual([
    'delta',
    'beta',
    'alpha',
  ])
  expect(ordered(SORT_OPTIONS.MOST_REQUESTS, modelOrder)).toEqual([
    'beta',
    'delta',
    'alpha',
  ])
  expect(ordered(SORT_OPTIONS.MOST_TOKENS, modelOrder)).toEqual([
    'alpha',
    'delta',
    'beta',
  ])
  expect(ordered(SORT_OPTIONS.NAME, modelOrder)).toEqual([
    'alpha',
    'beta',
    'delta',
  ])
  expect(ordered(SORT_OPTIONS.RECOMMENDED)).toEqual(['alpha', 'beta', 'delta'])
})

test('request price sorting uses only selected provider groups and leaves the catalogue intact', () => {
  const shared = pricingModel('shared', {
    enable_groups: ['default', 'premium'],
    group_ratio: { default: 1, premium: 2 },
    quota_type: 1,
    model_price: 0.1,
    ordinary_pricing: true,
    ordinary_price_available: true,
    ordinary_pricing_groups: ['default'],
    billing_plugin_variants: [
      {
        plugin_key: 'task',
        plugin_name: 'Task',
        enable_groups: ['premium'],
        billing_expr: 'tier("work", u("seconds") * 0.6)',
        billing_usage_schema: { seconds: { type: 'number', unit: 'second' } },
        billing_usage_examples: [{ label: 'one', facts: { seconds: 1 } }],
      },
    ],
  })
  const second = pricingModel('second', {
    quota_type: 1,
    model_price: 0.3,
    enable_groups: ['default', 'premium'],
    group_ratio: { default: 1, premium: 2 },
  })
  const list = [shared, second]
  const sorted = (group: string) =>
    sortModels(list, SORT_OPTIONS.REQUEST_PRICE_LOW, group).map(
      (row) => row.model_name
    )
  expect(sorted('premium')).toEqual(['second', 'shared'])
  expect(sorted('default')).toEqual(['shared', 'second'])
  expect(shared.enable_groups).toEqual(['default', 'premium'])
})
