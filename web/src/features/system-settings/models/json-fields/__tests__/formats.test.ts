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
import { describe, expect, it } from 'vitest'

import {
  conversionRuleFormat,
  geminiVersionsFormat,
  linesFormat,
  maxTokensFormat,
  modelHeadersFormat,
  nextRowId,
  safetyFormat,
  safetyLevel,
  storedJson,
  withSafetyLevel,
  type JsonFormat,
} from '../formats'

const pretty = (value: unknown) => JSON.stringify(value, null, 2)

function open<Content>(format: JsonFormat<Content>, text: string) {
  const content = format.read(text)
  if (content === undefined) throw new Error(`not shown as a form: ${text}`)
  return content
}

describe('showing stored code as a form and back', () => {
  it.each([
    [
      'default max tokens',
      maxTokensFormat,
      { default: 8192, 'claude-3-haiku': 4096, zero: 0 },
    ],
    ['max tokens without a default', maxTokensFormat, { 'claude-3': 1 }],
    [
      'versions',
      geminiVersionsFormat,
      { 'gemini-1.0-pro': 'v1', default: 'v1beta' },
    ],
    [
      'headers',
      modelHeadersFormat,
      {
        'claude-a': { 'anthropic-beta': ['one', 'two,three'], 'x-a': ['b'] },
        'claude-b': { 'anthropic-beta': ['one'] },
      },
    ],
    ['a list', linesFormat, ['kimi-k2-thinking', 're:^a{1,3}$']],
    [
      'safety levels',
      safetyFormat,
      {
        HARM_CATEGORY_HARASSMENT: 'BLOCK_NONE',
        default: 'OFF',
        HARM_CATEGORY_CIVIC_INTEGRITY: '',
      },
    ],
    [
      'the conversion rule',
      conversionRuleFormat,
      {
        all_channels: false,
        enabled: true,
        channel_ids: [3, 1],
        model_patterns: ['^gpt-4o.*$'],
        later_added: { kept: true },
      },
    ],
    ['the default conversion rule', conversionRuleFormat, { enabled: false }],
  ] as Array<[string, JsonFormat<unknown>, unknown]>)(
    'keeps %s exactly as it was',
    (_, format, value) => {
      const text = pretty(value)
      expect(format.write(open(format, text))).toBe(text)
      expect(format.problem(text)).toBeUndefined()
    }
  )

  it.each([
    [maxTokensFormat, '{}'],
    [geminiVersionsFormat, '{}'],
    [modelHeadersFormat, '{}'],
    [safetyFormat, '{}'],
    [conversionRuleFormat, '{}'],
    [linesFormat, '[]'],
  ] as Array<[JsonFormat<unknown>, '{}' | '[]']>)(
    'shows an empty setting as an empty form',
    (format, empty) => {
      for (const text of ['', ' ', 'null', empty]) {
        expect(format.write(open(format, text))).toBe(empty)
        expect(format.problem(text)).toBeUndefined()
        expect(storedJson(text, empty)).toBe(empty)
      }
    }
  )

  it.each([
    ['broken code', maxTokensFormat, '{"default": '],
    ['another shape', maxTokensFormat, '[1]'],
    ['a model listed twice', maxTokensFormat, '{"a": 1, "a": 2}'],
    ['a number in quotes', maxTokensFormat, '{"a": "12"}'],
    ['a number as a version', geminiVersionsFormat, '{"a": 1}'],
    ['a model without headers', modelHeadersFormat, '{"a": {}}'],
    ['a header without a list', modelHeadersFormat, '{"a": {"b": "c"}}'],
    ['an entry with a line break', linesFormat, String.raw`["a\nb"]`],
    ['a number in a list', linesFormat, '[1]'],
    ['a nested safety level', safetyFormat, '{"default": {}}'],
    ['a channel name', conversionRuleFormat, '{"channel_ids": ["a"]}'],
    ['a switch as text', conversionRuleFormat, '{"enabled": "true"}'],
  ] as Array<[string, JsonFormat<unknown>, string]>)(
    'leaves %s to the code editor',
    (_, format, text) => {
      expect(format.read(text)).toBeUndefined()
    }
  )
})

describe('mistakes in a form', () => {
  const row = (model: string, value: string, id = 1) => ({ id, model, value })

  it('ignores a new row until something is typed', () => {
    expect(maxTokensFormat.write([row('', ' ')])).toBe('{}')
    expect(
      modelHeadersFormat.write([{ id: 0, model: '', header: '', value: '' }])
    ).toBe('{}')
  })

  it.each([
    ['a missing model', [row('', '1')]],
    ['a missing number', [row('claude', '')]],
    ['a repeated model', [row('claude', '1'), row(' claude ', '2', 2)]],
    ['a fraction', [row('claude', '1.5')]],
    ['a negative number', [row('claude', '-1')]],
    ['a number that is too large', [row('claude', '99999999999999999999')]],
    ['a unit', [row('claude', '8k')]],
  ])('does not save max tokens with %s', (_, rows) => {
    expect(maxTokensFormat.problem(maxTokensFormat.write(rows))).toBeTruthy()
  })

  it.each([
    ['no model', { model: '', header: 'x-a', value: 'b' }],
    ['no header', { model: 'claude', header: '', value: 'b' }],
    ['no value', { model: 'claude', header: 'x-a', value: ' , ' }],
    ['a space in the header', { model: 'claude', header: 'x a', value: 'b' }],
    ['a repeated header', { model: 'other', header: 'x-b', value: 'b' }],
  ])('does not save headers with %s', (_, entry) => {
    const rows = [
      { id: 0, model: 'other', header: 'x-b', value: 'a' },
      { id: 1, ...entry },
    ]
    expect(
      modelHeadersFormat.problem(modelHeadersFormat.write(rows))
    ).toBeTruthy()
  })

  it('puts headers of the same model together', () => {
    expect(
      JSON.parse(
        modelHeadersFormat.write([
          { id: 0, model: 'a', header: 'x-a', value: '1, 2' },
          { id: 1, model: 'b', header: 'x-a', value: '3' },
          { id: 2, model: 'a', header: 'x-b', value: '4' },
        ])
      )
    ).toEqual({
      a: { 'x-a': ['1', '2'], 'x-b': ['4'] },
      b: { 'x-a': ['3'] },
    })
  })
})

describe('mistakes in the code', () => {
  it.each([
    '[]',
    '{"default":""}',
    '{"model":null}',
    '{"model":3}',
    '{"model":"v9"}',
    '{"model":"v1/models"}',
    '{"model":"v1","model":"v1beta"}',
  ])('refuses %s as versions', (text) => {
    expect(geminiVersionsFormat.problem(text)).toBeTruthy()
  })

  it('names the wrong safety level and list', () => {
    expect(safetyFormat.problem('{"default":"BLOCK"}')).toBe(
      'Choose a safety level from the list.'
    )
    expect(linesFormat.problem('{"a":1}')).toBe(
      'The code does not have the structure this setting needs.'
    )
  })

  it('tells names in different objects and in texts apart', () => {
    expect(
      modelHeadersFormat.problem(
        '{"a": {"x-a": ["{\\"x-a\\":"]}, "b": {"x-a": ["1"]}}'
      )
    ).toBeUndefined()
  })
})

describe('safety levels', () => {
  it('returns to the exact text when a change is undone', () => {
    const text = pretty({
      HARM_CATEGORY_HARASSMENT: 'BLOCK_NONE',
      default: 'OFF',
    })
    const category = 'HARM_CATEGORY_HARASSMENT'
    const cleared = withSafetyLevel(open(safetyFormat, text), category, null)
    expect(safetyLevel(cleared, category)).toBeNull()
    expect(safetyFormat.write(cleared)).toBe(pretty({ default: 'OFF' }))
    expect(
      safetyFormat.write(withSafetyLevel(cleared, category, 'BLOCK_NONE'))
    ).toBe(text)
  })
})

it('gives a new row an id no other row has', () => {
  expect(nextRowId([])).toBe(0)
  expect(nextRowId([{ id: 4 }, { id: 2 }])).toBe(5)
})

describe('safe round trips for existing model settings', () => {
  it('allows all supported version strings including a model-only v1alpha mapping', () => {
    for (const raw of [
      '{}',
      '{"other":"v1alpha"}',
      '{"default":"v1beta","model":"v1"}',
    ]) {
      expect(geminiVersionsFormat.problem(raw)).toBeUndefined()
      expect(
        JSON.parse(geminiVersionsFormat.write(open(geminiVersionsFormat, raw)))
      ).toEqual(JSON.parse(raw))
    }
  })
  it('never coerces a one-item array into a Gemini version string', () => {
    expect(geminiVersionsFormat.problem('{"model":["v1"]}')).toBeTruthy()
  })
  it('rejects duplicate header names even when their casing differs', () => {
    expect(
      modelHeadersFormat.problem('{"a":{"X-One":["one"],"x-one":["other"]}}')
    ).toBeTruthy()
  })
  it('rejects unsupported header line breaks when editing raw text', () => {
    expect(
      modelHeadersFormat.problem(
        JSON.stringify({ a: { 'X-One': ['one\ntwo'] } })
      )
    ).toBeTruthy()
  })
  it('keeps unknown integer fields exactly in code mode when the browser cannot represent them', () => {
    const raw = '{"enabled":true,"future_value":9007199254740993}'
    expect(conversionRuleFormat.read(raw)).toBeUndefined()
    expect(storedJson(raw, '{}')).toContain('9007199254740993')
  })
  it('changing a switch preserves unedited model regular expressions verbatim', () => {
    const rule = open(
      conversionRuleFormat,
      JSON.stringify({ model_patterns: [' abc ', '^a$'] })
    )
    expect(
      JSON.parse(conversionRuleFormat.write({ ...rule, enabled: true }))
        .model_patterns
    ).toEqual([' abc ', '^a$'])
  })
})
