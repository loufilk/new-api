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
import { useNavigate } from '@tanstack/react-router'

import { formatTimestampToDate } from '@/lib/format'
import { cn } from '@/lib/utils'

import { AssetCard } from '../../components/asset-card'
import { TemplateCard } from '../../templates/components/template-card'
import type { StudioAsset } from '../../types'
import type { LibraryItem } from '../lib/library'
import { AssetMoreItems } from './asset-more-items'
import { AssetRow } from './asset-row'
import { CanvasCard } from './canvas-card'
import type { LibraryLayout } from './library-toolbar'

type LibraryItemsProps = {
  items: LibraryItem[]
  layout: LibraryLayout
  selecting: boolean
  selected: string[]
  onSelectedChange: (keys: string[]) => void
  onPreview: (asset: StudioAsset) => void
  onRename: (asset: StudioAsset) => void
}

/** The library's items as a grid of cards or a list of rows. */
export function LibraryItems(props: LibraryItemsProps) {
  const navigate = useNavigate()
  const isList = props.layout === 'list'

  const selection = (key: string) => {
    if (!props.selecting) return {}
    return {
      selected: props.selected.includes(key),
      onSelectedChange: (selected: boolean) =>
        props.onSelectedChange(
          selected
            ? [...props.selected, key]
            : props.selected.filter((item) => item !== key)
        ),
    }
  }

  const renderItem = (item: LibraryItem) => {
    if (item.type === 'canvas') {
      return (
        <CanvasCard
          canvas={item.canvas}
          layout={props.layout}
          {...selection(item.key)}
        />
      )
    }
    if (item.type === 'template') {
      return (
        <TemplateCard
          template={item.template}
          layout={props.layout}
          onOpen={(template) =>
            void navigate({
              to: '/studio/templates',
              search: { tab: template.kind, template: template.id },
            })
          }
        />
      )
    }
    const asset = item.asset
    const subtitle =
      asset.recipe?.model ||
      formatTimestampToDate(asset.createdAt, 'milliseconds')
    const more = (
      <AssetMoreItems
        asset={asset}
        onPreview={props.onPreview}
        onRename={props.onRename}
      />
    )
    if (isList) {
      return (
        <AssetRow
          asset={asset}
          subtitle={subtitle}
          more={more}
          onOpen={props.onPreview}
          {...selection(item.key)}
        />
      )
    }
    return (
      <AssetCard
        asset={asset}
        subtitle={subtitle}
        more={more}
        onOpen={props.onPreview}
        {...selection(item.key)}
      />
    )
  }

  return (
    <ul
      className={cn(
        isList
          ? 'flex flex-col gap-2'
          : 'grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5'
      )}
    >
      {props.items.map((item) => (
        <li key={item.key} className='min-w-0'>
          {renderItem(item)}
        </li>
      ))}
    </ul>
  )
}
