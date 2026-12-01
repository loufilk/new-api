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
/**
 * A brush stroke in image-relative units, so it can be replayed at any
 * resolution: on the on-screen canvas and on the full-size mask.
 */
export type MaskStroke = {
  /** Brush diameter as a fraction of the image width. */
  size: number
  /** Points with x and y in 0..1. */
  points: { x: number; y: number }[]
}

type Box = { left: number; top: number; width: number; height: number }

/** Pointer position relative to the displayed image, clamped to 0..1. */
export function toImagePoint(
  clientX: number,
  clientY: number,
  box: Box
): { x: number; y: number } {
  if (box.width <= 0 || box.height <= 0) return { x: 0, y: 0 }
  return {
    x: Math.min(1, Math.max(0, (clientX - box.left) / box.width)),
    y: Math.min(1, Math.max(0, (clientY - box.top) / box.height)),
  }
}

/**
 * Turn painted pixels into the mask `/v1/images/edits` expects: RGBA of the
 * same size, fully transparent where the user painted (the area to repaint)
 * and opaque everywhere else.
 */
export function paintToEditMask(
  painted: Uint8ClampedArray
): Uint8ClampedArray<ArrayBuffer> {
  const mask = new Uint8ClampedArray(painted.length)
  for (let index = 0; index < painted.length; index += 4) {
    // Anti-aliased brush edges count as painted from half coverage up.
    mask[index + 3] = painted[index + 3] >= 128 ? 0 : 255
  }
  return mask
}

/** Whether the mask asks for anything to be repainted. */
export function maskHasRepaintArea(mask: Uint8ClampedArray): boolean {
  for (let index = 3; index < mask.length; index += 4) {
    if (mask[index] === 0) return true
  }
  return false
}
