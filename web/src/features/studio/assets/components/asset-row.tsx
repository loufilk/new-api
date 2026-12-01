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

import { AssetActions } from '../../components/asset-actions'
import { AssetMedia } from '../../components/asset-media'
import type { StudioAsset } from '../../types'

type AssetRowProps = {
  asset: StudioAsset
  subtitle: string
  more: ReactNode
  onOpen: (asset: StudioAsset) => void
  /** Present in selection mode. */
  selected?: boolean
  onSelectedChange?: (selected: boolean) => void
}

/** List-view counterpart of `AssetCard`, with the same outer actions. */
export function AssetRow(props: AssetRowProps) {
  const { t } = useTranslation()
  const asset = props.asset

  return (
    <article
      className={cn(
        'bg-card flex min-w-0 items-center gap-2 rounded-lg border p-2',
        props.selected && 'ring-primary ring-2'
      )}
    >
      {props.onSelectedChange ? (
        <Checkbox
          checked={props.selected ?? false}
          onCheckedChange={(checked) =>
            props.onSelectedChange?.(checked === true)
          }
          aria-label={t('Select {{name}}', { name: asset.name })}
        />
      ) : null}
      <button
        type='button'
        className='size-12 shrink-0 overflow-hidden rounded-md'
        aria-label={t('Preview {{name}}', { name: asset.name })}
        onClick={() => props.onOpen(asset)}
      >
        <AssetMedia asset={asset} />
      </button>
      <div className='min-w-0 flex-1'>
        <p className='truncate text-sm font-medium' title={asset.name}>
          {asset.name}
        </p>
        <p className='text-muted-foreground truncate text-xs'>
          {props.subtitle}
        </p>
      </div>
      <AssetActions asset={asset} more={props.more} menuClassName='w-auto' />
    </article>
  )
}
