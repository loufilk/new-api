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
import { LayoutDashboard } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { toIntlLocale } from '@/i18n/languages'
import { formatTimestampRelative } from '@/lib/format'

import { AssetMedia } from '../../components/asset-media'
import { useStudioAssetStore } from '../../stores/asset-store'
import type { RecentStudioItem } from '../lib/recent-items'

type RecentCardProps = {
  item: RecentStudioItem
  onOpen: (item: RecentStudioItem) => void
}

/** A recent work or canvas: cover, name and when it was last updated. */
export function RecentCard(props: RecentCardProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const item = props.item
  const coverId = item.type === 'canvas' ? item.canvas.coverAssetId : item.id
  const cover = useStudioAssetStore((state) =>
    state.assets.find((asset) => asset.id === coverId && !asset.deletedAt)
  )
  const name = item.type === 'canvas' ? item.canvas.name : item.asset.name

  return (
    <button
      type='button'
      className='bg-card hover:bg-muted/50 focus-visible:ring-ring/50 flex w-full min-w-0 flex-col overflow-hidden rounded-lg border text-start outline-none focus-visible:ring-3'
      onClick={() => props.onOpen(item)}
    >
      <span className='bg-muted flex aspect-video w-full items-center justify-center'>
        {cover ? (
          <AssetMedia asset={cover} />
        ) : (
          <LayoutDashboard
            aria-hidden='true'
            className='text-muted-foreground size-6'
          />
        )}
      </span>
      <span className='flex min-w-0 flex-col p-2'>
        <span className='truncate text-sm font-medium'>{name}</span>
        <span className='text-muted-foreground truncate text-xs'>
          {item.type === 'canvas' ? t('Canvas') : t('Work')}
          {' · '}
          {formatTimestampRelative(item.updatedAt, 'milliseconds', locale)}
        </span>
      </span>
    </button>
  )
}
