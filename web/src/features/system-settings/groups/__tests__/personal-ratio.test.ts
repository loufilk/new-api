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

import { normalizePersonalRatio } from '../personal-ratio'

describe('personal rate input', () => {
  it('keeps explicit zero and precision separate from an empty draft', () => {
    expect(normalizePersonalRatio('0')).toBe('0')
    expect(normalizePersonalRatio(' 0.00000001 ')).toBe('0.00000001')
    expect(normalizePersonalRatio('10000')).toBe('10000')
    expect(normalizePersonalRatio('')).toBeNull()
  })

  it('rejects negative, scientific, oversized and over-precise values', () => {
    for (const value of ['-1', '1e-5', '10000.01', '0.123456789', '1.']) {
      expect(normalizePersonalRatio(value)).toBeNull()
    }
  })
})
