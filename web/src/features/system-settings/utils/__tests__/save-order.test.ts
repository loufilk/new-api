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

import { inSaveOrder } from '../save-order'

const order = (updates: Array<[string, unknown]>) =>
  inSaveOrder(updates, ([, value]) => value).map(([key]) => key)

describe('the order settings are saved in', () => {
  it('turns a feature on after storing what it needs', () => {
    expect(
      order([
        ['EmailDomainRestrictionEnabled', true],
        ['EmailDomainWhitelist', 'example.com'],
      ])
    ).toEqual(['EmailDomainWhitelist', 'EmailDomainRestrictionEnabled'])
  })

  it('turns a feature off before clearing what it needs', () => {
    expect(
      order([
        ['EmailDomainWhitelist', ''],
        ['EmailDomainRestrictionEnabled', false],
      ])
    ).toEqual(['EmailDomainRestrictionEnabled', 'EmailDomainWhitelist'])
  })

  it('otherwise keeps the order it was given', () => {
    expect(
      order([
        ['first', 'a'],
        ['second', 0],
        ['third', undefined],
      ])
    ).toEqual(['first', 'second', 'third'])
  })
})
