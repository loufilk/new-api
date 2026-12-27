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

import { validateGeminiVersionOverrides } from '../utils'

describe('Gemini version overrides', () => {
  test('allows a model-only map and each supported version', () => {
    for (const value of [
      '{}',
      '{"other":"v1alpha"}',
      '{"default":"v1beta","model":"v1"}',
    ]) {
      expect(validateGeminiVersionOverrides(value).valid).toBe(true)
    }
  })
  test('rejects empty input, non-maps and unsupported values', () => {
    for (const value of [
      '',
      'null',
      '[]',
      '{"default":""}',
      '{"model":null}',
      '{"model":3}',
      '{"model":"v9"}',
      '{"model":"v1/models"}',
    ]) {
      expect(validateGeminiVersionOverrides(value).valid).toBe(false)
    }
  })
})
