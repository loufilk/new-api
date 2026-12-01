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

import { maskHasRepaintArea, paintToEditMask, toImagePoint } from '../lib/mask'

function alphas(data: Uint8ClampedArray): number[] {
  return Array.from(
    { length: data.length / 4 },
    (_, index) => data[index * 4 + 3]
  )
}

describe('paintToEditMask', () => {
  it('makes painted pixels transparent and leaves the rest opaque', () => {
    // 2x1 picture: the first pixel is painted, the second is untouched.
    const painted = new Uint8ClampedArray([255, 59, 107, 255, 0, 0, 0, 0])

    const mask = paintToEditMask(painted)

    expect(mask).toHaveLength(painted.length)
    expect(alphas(mask)).toEqual([0, 255])
  })

  it('treats a faint anti-aliased edge as not painted', () => {
    const painted = new Uint8ClampedArray([255, 59, 107, 40, 255, 59, 107, 200])

    expect(alphas(paintToEditMask(painted))).toEqual([255, 0])
  })
})

describe('maskHasRepaintArea', () => {
  it('reports false when nothing was painted', () => {
    const mask = paintToEditMask(new Uint8ClampedArray(16))

    expect(maskHasRepaintArea(mask)).toBe(false)
  })

  it('reports true when one pixel was painted', () => {
    const painted = new Uint8ClampedArray(16)
    painted[11] = 255

    expect(maskHasRepaintArea(paintToEditMask(painted))).toBe(true)
  })
})

describe('toImagePoint', () => {
  const box = { left: 100, top: 50, width: 200, height: 100 }

  it('maps a pointer position to image-relative coordinates', () => {
    expect(toImagePoint(150, 100, box)).toEqual({ x: 0.25, y: 0.5 })
  })

  it('clamps positions outside the image to its edge', () => {
    expect(toImagePoint(0, 500, box)).toEqual({ x: 0, y: 1 })
  })

  it('returns the origin when the image has no size yet', () => {
    expect(toImagePoint(10, 10, { ...box, width: 0 })).toEqual({ x: 0, y: 0 })
  })
})
