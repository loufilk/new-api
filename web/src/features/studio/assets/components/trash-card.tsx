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
import { RotateCcw, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { formatTimestampToDate } from '@/lib/format'

import { AssetMedia } from '../../components/asset-media'
import { CanvasCover } from '../../components/canvas-cover'
import type { LibraryItem } from '../lib/library'

/** A deleted asset or canvas with its restore and permanent-delete buttons. */
export function TrashCard(props: {
  item: LibraryItem
  selected: boolean
  onSelectedChange: (selected: boolean) => void
  onRestore: () => void
  onDelete: () => void
}) {
  const { t } = useTranslation()
  const item = props.item
  if (item.type === 'template') return null
  const record = item.type === 'asset' ? item.asset : item.canvas

  return (
    <article className='bg-card relative flex min-w-0 flex-col overflow-hidden rounded-lg border'>
      <div className='relative aspect-square'>
        {item.type === 'asset' ? (
          <AssetMedia asset={item.asset} />
        ) : (
          <CanvasCover canvas={item.canvas} className='size-full' />
        )}
        <Checkbox
          className='bg-background absolute top-2 left-2'
          checked={props.selected}
          onCheckedChange={(checked) =>
            props.onSelectedChange(checked === true)
          }
          aria-label={t('Select {{name}}', { name: record.name })}
        />
      </div>
      <div className='flex min-w-0 flex-col gap-2 p-2'>
        <div className='min-w-0'>
          <p className='truncate text-sm font-medium' title={record.name}>
            {record.name}
          </p>
          <p className='text-muted-foreground truncate text-xs'>
            {t('Deleted {{time}}', {
              time: formatTimestampToDate(record.deletedAt, 'milliseconds'),
            })}
          </p>
        </div>
        <div className='flex flex-wrap gap-1'>
          <Button
            type='button'
            variant='outline'
            size='xs'
            aria-label={t('Restore {{name}}', { name: record.name })}
            onClick={props.onRestore}
          >
            <RotateCcw aria-hidden='true' />
            {t('Restore')}
          </Button>
          <Button
            type='button'
            variant='destructive'
            size='xs'
            aria-label={t('Delete {{name}} permanently', { name: record.name })}
            onClick={props.onDelete}
          >
            <Trash2 aria-hidden='true' />
            {t('Delete permanently')}
          </Button>
        </div>
      </div>
    </article>
  )
}
