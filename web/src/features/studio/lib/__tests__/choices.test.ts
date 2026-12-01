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

import { pickStudioModel, snapChoice } from '../choices'

describe('snapChoice', () => {
  it('keeps the value while it is offered', () => {
    expect(snapChoice('edit', ['generate', 'edit'])).toBe('edit')
  })

  it('falls back to the first option when the value is not offered', () => {
    expect(snapChoice('upscale', ['generate', 'edit'])).toBe('generate')
  })

  it('keeps the value when nothing is offered', () => {
    expect(snapChoice('generate', [])).toBe('generate')
  })
})

describe('pickStudioModel', () => {
  const models = [{ name: 'a' }, { name: 'b' }, { name: 'c' }]

  it('keeps the stored model when it is available', () => {
    expect(pickStudioModel(models, 'c', ['b'])?.name).toBe('c')
  })

  it('defaults to the first favourite model', () => {
    expect(pickStudioModel(models, '', ['b'])?.name).toBe('b')
  })

  it('defaults to the first model without favourites', () => {
    expect(pickStudioModel(models, 'gone', [])?.name).toBe('a')
  })

  it('returns null when the account has no model', () => {
    expect(pickStudioModel([], 'gone', ['b'])).toBeNull()
  })
})
