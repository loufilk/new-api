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
  OUTPAINT_MAX_EDGE,
  outpaintAddsArea,
  outpaintLayout,
  outpaintMask,
} from '../lib/outpaint'

describe('outpaintLayout', () => {
  it('widens a square picture to 16:9 with the original centred', () => {
    const layout = outpaintLayout(900, 900, { mode: 'ratio', ratio: '16:9' })

    expect(layout).toEqual({
      width: 1600,
      height: 900,
      x: 350,
      y: 0,
      imageWidth: 900,
      imageHeight: 900,
    })
  })

  it('grows the height when the target ratio is taller than the picture', () => {
    const layout = outpaintLayout(1600, 900, { mode: 'ratio', ratio: '1:1' })

    expect(layout).toMatchObject({ width: 1600, height: 1600, x: 0, y: 350 })
  })

  it('adds per-side padding as a share of the matching dimension', () => {
    const layout = outpaintLayout(1000, 500, {
      mode: 'padding',
      top: 10,
      right: 50,
      bottom: 0,
      left: 25,
    })

    expect(layout).toMatchObject({ width: 1750, height: 550, x: 250, y: 50 })
  })

  it('limits out-of-range padding to 0..100 percent', () => {
    const layout = outpaintLayout(100, 100, {
      mode: 'padding',
      top: -20,
      right: 400,
      bottom: Number.NaN,
      left: 0,
    })

    expect(layout).toMatchObject({ width: 200, height: 100, x: 0, y: 0 })
  })

  it('scales everything down when the result exceeds the largest edge', () => {
    const layout = outpaintLayout(4096, 4096, { mode: 'ratio', ratio: '16:9' })

    expect(layout.width).toBe(OUTPAINT_MAX_EDGE)
    expect(layout.height).toBe(2304)
    expect(layout.imageWidth).toBe(2304)
    expect(layout.x).toBe(896)
  })
})

describe('outpaintAddsArea', () => {
  it('is false when the picture already has the target ratio', () => {
    const layout = outpaintLayout(1600, 900, { mode: 'ratio', ratio: '16:9' })

    expect(outpaintAddsArea(layout)).toBe(false)
  })

  it('is true when any side grows', () => {
    const layout = outpaintLayout(100, 100, {
      mode: 'padding',
      top: 0,
      right: 0,
      bottom: 10,
      left: 0,
    })

    expect(outpaintAddsArea(layout)).toBe(true)
  })
})

describe('outpaintMask', () => {
  it('is opaque over the original and transparent over the new border', () => {
    const mask = outpaintMask({
      width: 4,
      height: 2,
      x: 1,
      y: 0,
      imageWidth: 2,
      imageHeight: 2,
    })

    const alphas = Array.from({ length: 8 }, (_, index) => mask[index * 4 + 3])
    expect(alphas).toEqual([0, 255, 255, 0, 0, 255, 255, 0])
  })
})
