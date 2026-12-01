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
import { Copy, Download, MoreHorizontal, Star } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { cn } from '@/lib/utils'

import { AssetMedia } from '../../components/asset-media'
import {
  downloadStudioAsset,
  toggleStudioFavorite,
  useStudioActions,
} from '../../lib/actions'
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
  const actions = useStudioActions()
  const asset = props.asset
  const recipe = asset.recipe
  const favoriteLabel = asset.favorite
    ? t('Remove from favorites')
    : t('Add to favorites')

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
      <Button
        type='button'
        variant='ghost'
        size='icon-sm'
        aria-label={t('Download')}
        title={t('Download')}
        onClick={() => void downloadStudioAsset(asset)}
      >
        <Download aria-hidden='true' />
      </Button>
      <Button
        type='button'
        variant='ghost'
        size='icon-sm'
        aria-label={favoriteLabel}
        aria-pressed={asset.favorite}
        title={favoriteLabel}
        onClick={() => toggleStudioFavorite(asset)}
      >
        <Star
          aria-hidden='true'
          className={cn(asset.favorite && 'fill-amber-400 text-amber-500')}
        />
      </Button>
      {recipe ? (
        <Button
          type='button'
          variant='ghost'
          size='icon-sm'
          aria-label={t('Remake')}
          title={t('Remake')}
          onClick={() => actions.remake(recipe)}
        >
          <Copy aria-hidden='true' />
        </Button>
      ) : null}
      <DropdownMenu modal={false}>
        <DropdownMenuTrigger
          render={
            <Button
              type='button'
              variant='ghost'
              size='icon-sm'
              aria-label={t('More')}
            />
          }
        >
          <MoreHorizontal aria-hidden='true' />
        </DropdownMenuTrigger>
        <DropdownMenuContent align='end' className='w-auto'>
          {props.more}
        </DropdownMenuContent>
      </DropdownMenu>
    </article>
  )
}
