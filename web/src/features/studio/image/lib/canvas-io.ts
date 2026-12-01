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
import { maskHasRepaintArea, paintToEditMask, type MaskStroke } from './mask'
import { outpaintMask, type OutpaintLayout } from './outpaint'

/** Browser glue around the pure pixel functions in `mask.ts` and `outpaint.ts`. */

export function loadImage(url: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const image = new Image()
    image.addEventListener('load', () => resolve(image))
    image.addEventListener('error', () =>
      reject(new Error('This image could not be read.'))
    )
    image.src = url
  })
}

function createCanvas(
  width: number,
  height: number
): { canvas: HTMLCanvasElement; context: CanvasRenderingContext2D } {
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const context = canvas.getContext('2d')
  if (!context) throw new Error('This image could not be read.')
  return { canvas, context }
}

function toPng(canvas: HTMLCanvasElement): Promise<Blob> {
  return new Promise((resolve, reject) => {
    canvas.toBlob((blob) => {
      if (blob) resolve(blob)
      else reject(new Error('This image could not be read.'))
    }, 'image/png')
  })
}

function rgbaToPng(
  data: Uint8ClampedArray<ArrayBuffer>,
  width: number,
  height: number
): Promise<Blob> {
  const { canvas, context } = createCanvas(width, height)
  context.putImageData(new ImageData(data, width, height), 0, 0)
  return toPng(canvas)
}

/** Replay strokes on a canvas of any size. */
export function drawMaskStrokes(
  context: CanvasRenderingContext2D,
  strokes: MaskStroke[],
  width: number,
  height: number
): void {
  context.clearRect(0, 0, width, height)
  context.lineCap = 'round'
  context.lineJoin = 'round'
  context.strokeStyle = '#ff3b6b'
  context.fillStyle = '#ff3b6b'
  for (const stroke of strokes) {
    const first = stroke.points[0]
    if (!first) continue
    const diameter = Math.max(1, stroke.size * width)
    if (stroke.points.length === 1) {
      context.beginPath()
      context.arc(
        first.x * width,
        first.y * height,
        diameter / 2,
        0,
        Math.PI * 2
      )
      context.fill()
      continue
    }
    context.lineWidth = diameter
    context.beginPath()
    context.moveTo(first.x * width, first.y * height)
    for (const point of stroke.points.slice(1)) {
      context.lineTo(point.x * width, point.y * height)
    }
    context.stroke()
  }
}

/** Full-size mask PNG for the strokes, or null when nothing is painted. */
export async function renderStrokeMask(
  strokes: MaskStroke[],
  width: number,
  height: number
): Promise<Blob | null> {
  const { context } = createCanvas(width, height)
  drawMaskStrokes(context, strokes, width, height)
  const mask = paintToEditMask(context.getImageData(0, 0, width, height).data)
  if (!maskHasRepaintArea(mask)) return null
  return rgbaToPng(mask, width, height)
}

/** The enlarged PNG with the original placed per the layout, and its mask. */
export async function renderOutpaint(
  image: HTMLImageElement,
  layout: OutpaintLayout,
  name: string
): Promise<{ file: File; mask: Blob }> {
  const { canvas, context } = createCanvas(layout.width, layout.height)
  context.drawImage(
    image,
    layout.x,
    layout.y,
    layout.imageWidth,
    layout.imageHeight
  )
  const [picture, mask] = await Promise.all([
    toPng(canvas),
    rgbaToPng(outpaintMask(layout), layout.width, layout.height),
  ])
  const base = name.replace(/\.[^.]+$/, '') || 'image'
  return {
    file: new File([picture], `${base}-expanded.png`, { type: 'image/png' }),
    mask,
  }
}
