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
import { Copy, Pencil, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { formatTimestampToDate } from '@/lib/format'

import { CanvasCover } from '../../components/canvas-cover'
import type { StudioCanvas } from '../../types'

type CanvasCardProps = {
  canvas: StudioCanvas
  onOpen: () => void
  onRename: () => void
  onDuplicate: () => void
  onTrash: () => void
}

/** A recent canvas: cover, name, update time and its four actions. */
export function CanvasCard(props: CanvasCardProps) {
  const { t } = useTranslation()
  const canvas = props.canvas

  return (
    <article className='bg-card flex min-w-0 flex-col overflow-hidden rounded-lg border'>
      <button
        type='button'
        className='focus-visible:ring-ring block aspect-video w-full outline-none focus-visible:ring-2 focus-visible:ring-inset'
        aria-label={t('Open {{name}}', { name: canvas.name })}
        onClick={props.onOpen}
      >
        <CanvasCover canvas={canvas} className='size-full' />
      </button>
      <div className='flex min-w-0 items-center gap-1 p-2'>
        <div className='min-w-0 flex-1'>
          <h3 className='truncate text-sm font-medium' title={canvas.name}>
            {canvas.name}
          </h3>
          <p className='text-muted-foreground truncate text-xs'>
            {t('Updated {{time}}', {
              time: formatTimestampToDate(canvas.updatedAt, 'milliseconds'),
            })}
          </p>
        </div>
        <Button
          variant='ghost'
          size='icon-sm'
          aria-label={t('Rename {{name}}', { name: canvas.name })}
          title={t('Rename')}
          onClick={props.onRename}
        >
          <Pencil aria-hidden='true' />
        </Button>
        <Button
          variant='ghost'
          size='icon-sm'
          aria-label={t('Duplicate {{name}}', { name: canvas.name })}
          title={t('Make a copy')}
          onClick={props.onDuplicate}
        >
          <Copy aria-hidden='true' />
        </Button>
        <Button
          variant='ghost'
          size='icon-sm'
          aria-label={t('Move {{name}} to the recycle bin', {
            name: canvas.name,
          })}
          title={t('Move to recycle bin')}
          onClick={props.onTrash}
        >
          <Trash2 aria-hidden='true' />
        </Button>
      </div>
    </article>
  )
}
