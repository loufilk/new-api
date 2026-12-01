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

import type { StudioAsset, StudioCanvas } from '../../types'
import { recentStudioItems } from '../lib/recent-items'

function asset(id: string, change: Partial<StudioAsset> = {}): StudioAsset {
  return {
    id,
    kind: 'work',
    mediaType: 'image',
    name: id,
    source: { type: 'url', url: `https://example.com/${id}.png` },
    favorite: false,
    createdAt: 1,
    updatedAt: 1,
    ...change,
  }
}

function canvas(id: string, change: Partial<StudioCanvas> = {}): StudioCanvas {
  return {
    id,
    name: id,
    document: { nodes: [], edges: [] },
    favorite: false,
    createdAt: 1,
    updatedAt: 1,
    ...change,
  }
}

describe('recentStudioItems', () => {
  it('mixes works and canvases by update time and keeps the newest four', () => {
    const items = recentStudioItems(
      [
        asset('a1', { updatedAt: 10 }),
        asset('a2', { updatedAt: 50 }),
        asset('a3', { updatedAt: 30 }),
      ],
      [canvas('c1', { updatedAt: 40 }), canvas('c2', { updatedAt: 20 })],
      4
    )

    expect(items.map((item) => item.id)).toEqual(['a2', 'c1', 'a3', 'c2'])
  })

  it('leaves out uploaded materials and items in the recycle bin', () => {
    const items = recentStudioItems(
      [
        asset('material', { kind: 'material', updatedAt: 9 }),
        asset('trashed', { deletedAt: 5, updatedAt: 8 }),
        asset('kept', { updatedAt: 7 }),
      ],
      [canvas('trashed-canvas', { deletedAt: 5, updatedAt: 6 })],
      4
    )

    expect(items.map((item) => item.id)).toEqual(['kept'])
  })

  it('returns nothing for a new account', () => {
    expect(recentStudioItems([], [], 4)).toEqual([])
  })
})
