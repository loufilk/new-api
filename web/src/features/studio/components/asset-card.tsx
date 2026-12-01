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
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Checkbox } from '@/components/ui/checkbox'
import { cn } from '@/lib/utils'

import type { StudioAsset } from '../types'
import { AssetActions } from './asset-actions'
import { AssetMedia } from './asset-media'

type AssetCardProps = {
  asset: StudioAsset
  /** `DropdownMenuItem`s for the "More" menu; the menu is hidden when empty. */
  more?: ReactNode
  onOpen?: (asset: StudioAsset) => void
  /** Present in selection mode. */
  selected?: boolean
  onSelectedChange?: (selected: boolean) => void
  subtitle?: string
  className?: string
}

/**
 * Result card used by the image page, the video page and the asset library.
 * Outer actions are fixed by the product spec: download, favorite, remake.
 */
export function AssetCard(props: AssetCardProps) {
  const { t } = useTranslation()
  const asset = props.asset

  return (
    <article
      className={cn(
        'bg-card group relative flex flex-col overflow-hidden rounded-lg border',
        props.selected && 'ring-primary ring-2',
        props.className
      )}
    >
      <div className='relative aspect-square'>
        {asset.mediaType === 'image' && props.onOpen ? (
          <button
            type='button'
            className='size-full cursor-zoom-in'
            aria-label={t('Preview {{name}}', { name: asset.name })}
            onClick={() => props.onOpen?.(asset)}
          >
            <AssetMedia asset={asset} />
          </button>
        ) : (
          <AssetMedia asset={asset} controls={asset.mediaType !== 'image'} />
        )}
        {props.onSelectedChange ? (
          <Checkbox
            className='bg-background absolute top-2 left-2'
            checked={props.selected ?? false}
            onCheckedChange={(checked) =>
              props.onSelectedChange?.(checked === true)
            }
            aria-label={t('Select {{name}}', { name: asset.name })}
          />
        ) : null}
      </div>
      <div className='flex min-w-0 items-center gap-1 p-2'>
        <div className='min-w-0 flex-1'>
          <p className='truncate text-sm font-medium' title={asset.name}>
            {asset.name}
          </p>
          {props.subtitle ? (
            <p className='text-muted-foreground truncate text-xs'>
              {props.subtitle}
            </p>
          ) : null}
        </div>
        <AssetActions asset={asset} more={props.more} />
      </div>
    </article>
  )
}
