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
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { cn } from '@/lib/utils'

import {
  downloadStudioAsset,
  toggleStudioFavorite,
  useStudioActions,
} from '../lib/actions'
import type { StudioAsset } from '../types'

type AssetActionsProps = {
  asset: StudioAsset
  /** `DropdownMenuItem`s for the "More" menu; the menu is hidden when empty. */
  more?: ReactNode
  menuClassName?: string
}

/**
 * Outer actions of an asset, fixed by the product spec: download, favorite,
 * remake, and a "More" menu supplied by the page.
 */
export function AssetActions(props: AssetActionsProps) {
  const { t } = useTranslation()
  const actions = useStudioActions()
  const asset = props.asset
  const recipe = asset.recipe
  const favoriteLabel = asset.favorite
    ? t('Remove from favorites')
    : t('Add to favorites')

  return (
    <>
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
      {props.more ? (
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
          <DropdownMenuContent align='end' className={props.menuClassName}>
            {props.more}
          </DropdownMenuContent>
        </DropdownMenu>
      ) : null}
    </>
  )
}
