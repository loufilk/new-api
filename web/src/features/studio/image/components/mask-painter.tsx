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
import { Eraser, Undo2 } from 'lucide-react'
import { useEffect, useId, useRef, useState, type PointerEvent } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Slider } from '@/components/ui/slider'

import type { DraftFile } from '../../stores/draft-store'
import { drawMaskStrokes } from '../lib/canvas-io'
import { toImagePoint, type MaskStroke } from '../lib/mask'
import {
  useImageEditSessionStore,
  useMaskStrokes,
} from '../stores/edit-session-store'

/** Longest edge of the on-screen canvas; the real mask is rendered full size. */
const DISPLAY_EDGE = 1024

type MaskPainterProps = {
  source: DraftFile
}

/** Paint over the image to mark the area the model should repaint. */
export function MaskPainter(props: MaskPainterProps) {
  const { t } = useTranslation()
  const brushLabel = useId()
  const canvas = useRef<HTMLCanvasElement>(null)
  const strokes = useMaskStrokes(props.source.id)
  const brush = useImageEditSessionStore((state) => state.brush)
  const setBrush = useImageEditSessionStore((state) => state.setBrush)
  const setStrokes = useImageEditSessionStore((state) => state.setStrokes)
  const [live, setLive] = useState<MaskStroke | null>(null)
  const [size, setSize] = useState({ width: 0, height: 0 })

  useEffect(() => {
    const element = canvas.current
    const context = element?.getContext('2d')
    if (!element || !context) return
    drawMaskStrokes(
      context,
      live ? [...strokes, live] : strokes,
      element.width,
      element.height
    )
  }, [strokes, live, size])

  const pointOf = (event: PointerEvent<HTMLCanvasElement>) =>
    toImagePoint(
      event.clientX,
      event.clientY,
      event.currentTarget.getBoundingClientRect()
    )

  const begin = (event: PointerEvent<HTMLCanvasElement>) => {
    if (event.pointerType === 'mouse' && event.button !== 0) return
    event.currentTarget.setPointerCapture(event.pointerId)
    setLive({ size: brush / 100, points: [pointOf(event)] })
  }

  const extend = (event: PointerEvent<HTMLCanvasElement>) => {
    if (!live) return
    setLive({ ...live, points: [...live.points, pointOf(event)] })
  }

  const commit = () => {
    if (!live) return
    setStrokes(props.source.id, [...strokes, live])
    setLive(null)
  }

  return (
    <div className='flex flex-col gap-2'>
      <div className='flex flex-wrap items-center gap-x-4 gap-y-2'>
        <div className='flex min-w-40 flex-1 items-center gap-2'>
          <span id={brushLabel} className='text-sm whitespace-nowrap'>
            {t('Brush size')}
          </span>
          <Slider
            className='flex-1 py-1.5'
            min={2}
            max={30}
            step={1}
            value={[brush]}
            aria-labelledby={brushLabel}
            onValueChange={(next) =>
              setBrush(Array.isArray(next) ? next[0] : next)
            }
          />
        </div>
        <Button
          type='button'
          variant='outline'
          size='sm'
          disabled={strokes.length === 0}
          onClick={() => setStrokes(props.source.id, strokes.slice(0, -1))}
        >
          <Undo2 aria-hidden='true' />
          {t('Undo')}
        </Button>
        <Button
          type='button'
          variant='outline'
          size='sm'
          disabled={strokes.length === 0}
          onClick={() => setStrokes(props.source.id, [])}
        >
          <Eraser aria-hidden='true' />
          {t('Clear')}
        </Button>
      </div>
      <div className='bg-muted/40 flex justify-center overflow-hidden rounded-md border'>
        <div className='relative'>
          <img
            src={props.source.previewUrl}
            alt={props.source.file.name}
            className='block max-h-[60vh] max-w-full select-none'
            draggable={false}
            onLoad={(event) => {
              const image = event.currentTarget
              const scale = Math.min(
                1,
                DISPLAY_EDGE / Math.max(image.naturalWidth, image.naturalHeight)
              )
              setSize({
                width: Math.round(image.naturalWidth * scale),
                height: Math.round(image.naturalHeight * scale),
              })
            }}
          />
          <canvas
            ref={canvas}
            width={size.width}
            height={size.height}
            role='img'
            aria-label={t('Area to repaint. Paint with the mouse or a finger.')}
            className='absolute inset-0 size-full cursor-crosshair touch-none opacity-60'
            onPointerDown={begin}
            onPointerMove={extend}
            onPointerUp={commit}
            onPointerCancel={commit}
          />
        </div>
      </div>
      <p className='text-muted-foreground text-xs'>
        {t(
          'Paint over the area you want to change. Everything else stays as it is.'
        )}
      </p>
    </div>
  )
}
