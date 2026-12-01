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
import { ArrowUpRight, Star, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { cn } from '@/lib/utils'

import { CanvasCover } from '../../components/canvas-cover'
import { useStudioActions } from '../../lib/actions'
import { useStudioCanvasStore } from '../../stores/canvas-store'
import type { StudioCanvas } from '../../types'

type CanvasCardProps = {
  canvas: StudioCanvas
  layout: 'grid' | 'list'
  /** Present in selection mode. */
  selected?: boolean
  onSelectedChange?: (selected: boolean) => void
}

/** A canvas project in the asset library: open, favourite, recycle. */
export function CanvasCard(props: CanvasCardProps) {
  const { t } = useTranslation()
  const actions = useStudioActions()
  const canvas = props.canvas
  const isList = props.layout === 'list'
  const favoriteLabel = canvas.favorite
    ? t('Remove from favorites')
    : t('Add to favorites')

  return (
    <article
      className={cn(
        'bg-card relative flex min-w-0 overflow-hidden rounded-lg border',
        isList ? 'items-center gap-2 p-2' : 'flex-col',
        props.selected && 'ring-primary ring-2'
      )}
    >
      {props.onSelectedChange ? (
        <Checkbox
          className={cn(!isList && 'bg-background absolute top-2 left-2 z-10')}
          checked={props.selected ?? false}
          onCheckedChange={(checked) =>
            props.onSelectedChange?.(checked === true)
          }
          aria-label={t('Select {{name}}', { name: canvas.name })}
        />
      ) : null}
      <button
        type='button'
        className={cn(
          'shrink-0 overflow-hidden',
          isList ? 'size-12 rounded-md' : 'aspect-square w-full'
        )}
        aria-label={t('Open {{name}}', { name: canvas.name })}
        onClick={() => actions.openCanvas(canvas.id)}
      >
        <CanvasCover canvas={canvas} className='size-full' />
      </button>
      <div
        className={cn(
          'flex min-w-0 flex-1 items-center gap-1',
          !isList && 'p-2'
        )}
      >
        <div className='min-w-0 flex-1'>
          <p className='truncate text-sm font-medium' title={canvas.name}>
            {canvas.name}
          </p>
          <p className='text-muted-foreground truncate text-xs'>
            {t('Canvas')}
          </p>
        </div>
        <Button
          type='button'
          variant='ghost'
          size='icon-sm'
          aria-label={t('Open')}
          title={t('Open')}
          onClick={() => actions.openCanvas(canvas.id)}
        >
          <ArrowUpRight aria-hidden='true' />
        </Button>
        <Button
          type='button'
          variant='ghost'
          size='icon-sm'
          aria-label={favoriteLabel}
          aria-pressed={canvas.favorite}
          title={favoriteLabel}
          onClick={() =>
            useStudioCanvasStore
              .getState()
              .setFavorite([canvas.id], !canvas.favorite)
          }
        >
          <Star
            aria-hidden='true'
            className={cn(canvas.favorite && 'fill-amber-400 text-amber-500')}
          />
        </Button>
        <Button
          type='button'
          variant='ghost'
          size='icon-sm'
          aria-label={t('Move to recycle bin')}
          title={t('Move to recycle bin')}
          onClick={() => {
            useStudioCanvasStore.getState().moveToTrash([canvas.id])
            toast.success(t('Moved to the recycle bin'))
          }}
        >
          <Trash2 aria-hidden='true' />
        </Button>
      </div>
    </article>
  )
}
