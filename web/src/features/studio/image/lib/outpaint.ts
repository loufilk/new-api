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
/** How far to extend an image: to a target ratio, or by a share of each side. */
export type OutpaintExpansion =
  | { mode: 'ratio'; ratio: string }
  | {
      mode: 'padding'
      /** Percent of the image height (top, bottom) or width (left, right). */
      top: number
      right: number
      bottom: number
      left: number
    }

export type OutpaintLayout = {
  /** Size of the enlarged picture. */
  width: number
  height: number
  /** Where the original is drawn inside it, and at what size. */
  x: number
  y: number
  imageWidth: number
  imageHeight: number
}

export const OUTPAINT_RATIOS = ['1:1', '3:4', '4:3', '9:16', '16:9']
export const OUTPAINT_MAX_PADDING = 100
/** Longest edge sent to the model; larger results are scaled down to fit. */
export const OUTPAINT_MAX_EDGE = 4096

function clampPercent(value: number): number {
  if (!Number.isFinite(value)) return 0
  return Math.min(OUTPAINT_MAX_PADDING, Math.max(0, value))
}

/**
 * Geometry of the enlarged picture. A target ratio grows the smallest canvas
 * of that ratio around the centred original; padding grows each side on its
 * own.
 */
export function outpaintLayout(
  width: number,
  height: number,
  expansion: OutpaintExpansion
): OutpaintLayout {
  let left = 0
  let top = 0
  let fullWidth = width
  let fullHeight = height
  if (expansion.mode === 'ratio') {
    const [w, h] = expansion.ratio.split(':').map(Number)
    const target = w && h ? w / h : width / height
    if (target > width / height) fullWidth = Math.round(height * target)
    else fullHeight = Math.round(width / target)
    left = Math.floor((fullWidth - width) / 2)
    top = Math.floor((fullHeight - height) / 2)
  } else {
    left = Math.round((width * clampPercent(expansion.left)) / 100)
    top = Math.round((height * clampPercent(expansion.top)) / 100)
    const right = Math.round((width * clampPercent(expansion.right)) / 100)
    const bottom = Math.round((height * clampPercent(expansion.bottom)) / 100)
    fullWidth = left + width + right
    fullHeight = top + height + bottom
  }
  const scale = Math.min(1, OUTPAINT_MAX_EDGE / Math.max(fullWidth, fullHeight))
  return {
    width: Math.round(fullWidth * scale),
    height: Math.round(fullHeight * scale),
    x: Math.round(left * scale),
    y: Math.round(top * scale),
    imageWidth: Math.round(width * scale),
    imageHeight: Math.round(height * scale),
  }
}

/** Whether the layout leaves any new area for the model to paint. */
export function outpaintAddsArea(layout: OutpaintLayout): boolean {
  return layout.width > layout.imageWidth || layout.height > layout.imageHeight
}

/**
 * Mask for the enlarged picture: opaque over the original, transparent over
 * the new border the model has to paint.
 */
export function outpaintMask(
  layout: OutpaintLayout
): Uint8ClampedArray<ArrayBuffer> {
  const mask = new Uint8ClampedArray(layout.width * layout.height * 4)
  const lastRow = Math.min(layout.height, layout.y + layout.imageHeight)
  const lastColumn = Math.min(layout.width, layout.x + layout.imageWidth)
  for (let row = layout.y; row < lastRow; row += 1) {
    for (let column = layout.x; column < lastColumn; column += 1) {
      mask[(row * layout.width + column) * 4 + 3] = 255
    }
  }
  return mask
}
