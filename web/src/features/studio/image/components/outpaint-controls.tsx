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
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

import { ChoiceChips } from '../../components/choice-chips'
import { ParamField } from '../../components/param-field'
import type { DraftFile } from '../../stores/draft-store'
import {
  OUTPAINT_MAX_PADDING,
  OUTPAINT_RATIOS,
  outpaintLayout,
  type OutpaintExpansion,
} from '../lib/outpaint'
import { useImageEditSessionStore } from '../stores/edit-session-store'

type Side = 'top' | 'right' | 'bottom' | 'left'

const SIDES: { side: Side; label: string }[] = [
  { side: 'top', label: 'Top' },
  { side: 'right', label: 'Right' },
  { side: 'bottom', label: 'Bottom' },
  { side: 'left', label: 'Left' },
]

const DEFAULT_PADDING: OutpaintExpansion = {
  mode: 'padding',
  top: 25,
  right: 25,
  bottom: 25,
  left: 25,
}

type OutpaintControlsProps = {
  source: DraftFile
}

/** "扩图": pick a target ratio or grow each side, with a preview of the result. */
export function OutpaintControls(props: OutpaintControlsProps) {
  const { t } = useTranslation()
  const id = useId()
  const expansion = useImageEditSessionStore((state) => state.expansion)
  const setExpansion = useImageEditSessionStore((state) => state.setExpansion)
  const [size, setSize] = useState({ width: 0, height: 0 })
  const layout =
    size.width > 0 ? outpaintLayout(size.width, size.height, expansion) : null
  const aspect = layout ? layout.width / layout.height : 1

  return (
    <div className='grid gap-4 md:grid-cols-2'>
      <div className='flex flex-col gap-4'>
        <ParamField label={t('Expand by')}>
          <ChoiceChips
            label={t('Expand by')}
            value={expansion.mode}
            onChange={(mode) =>
              setExpansion(
                mode === 'ratio'
                  ? { mode: 'ratio', ratio: '16:9' }
                  : DEFAULT_PADDING
              )
            }
            options={[
              { value: 'ratio', label: t('Target ratio') },
              { value: 'padding', label: t('Each side') },
            ]}
          />
        </ParamField>
        {expansion.mode === 'ratio' ? (
          <ParamField label={t('Target ratio')}>
            <ChoiceChips
              label={t('Target ratio')}
              value={expansion.ratio}
              onChange={(ratio) => setExpansion({ mode: 'ratio', ratio })}
              options={OUTPAINT_RATIOS.map((ratio) => ({
                value: ratio,
                label: ratio,
              }))}
            />
          </ParamField>
        ) : (
          <div className='grid grid-cols-2 gap-3'>
            {SIDES.map((item) => (
              <div key={item.side} className='flex flex-col gap-1.5'>
                <Label htmlFor={`${id}-${item.side}`}>
                  {t(item.label)} (%)
                </Label>
                <Input
                  id={`${id}-${item.side}`}
                  type='number'
                  inputMode='numeric'
                  min={0}
                  max={OUTPAINT_MAX_PADDING}
                  step={5}
                  value={expansion[item.side]}
                  onChange={(event) =>
                    setExpansion({
                      ...expansion,
                      [item.side]: Math.min(
                        OUTPAINT_MAX_PADDING,
                        Math.max(0, Number(event.target.value) || 0)
                      ),
                    })
                  }
                />
              </div>
            ))}
          </div>
        )}
      </div>
      <div className='flex flex-col gap-1.5'>
        <div className='bg-muted/40 mx-auto flex aspect-square w-full max-w-72 items-center justify-center rounded-md border p-2'>
          <div
            className='border-primary/60 relative border border-dashed'
            style={{
              width: `${Math.min(1, aspect) * 100}%`,
              height: `${Math.min(1, 1 / aspect) * 100}%`,
            }}
          >
            <img
              src={props.source.previewUrl}
              alt={props.source.file.name}
              className='absolute'
              style={
                layout
                  ? {
                      left: `${(layout.x / layout.width) * 100}%`,
                      top: `${(layout.y / layout.height) * 100}%`,
                      width: `${(layout.imageWidth / layout.width) * 100}%`,
                      height: `${(layout.imageHeight / layout.height) * 100}%`,
                    }
                  : { visibility: 'hidden' }
              }
              onLoad={(event) =>
                setSize({
                  width: event.currentTarget.naturalWidth,
                  height: event.currentTarget.naturalHeight,
                })
              }
            />
          </div>
        </div>
        <p className='text-muted-foreground text-xs'>
          {layout
            ? t(
                'New size {{width}} × {{height}}. The dashed area will be painted.',
                {
                  width: layout.width,
                  height: layout.height,
                }
              )
            : t('Loading...')}
        </p>
      </div>
    </div>
  )
}
