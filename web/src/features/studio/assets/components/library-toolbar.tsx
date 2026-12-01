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
import { LayoutGrid, List, Search } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'

import type {
  LibraryFilters,
  LibraryItemKind,
  LibrarySort,
  LibraryTimeRange,
} from '../lib/library'

export type LibraryTab = 'works' | 'materials' | 'favorites'
export type LibraryLayout = 'grid' | 'list'

/** i18n keys. */
const KIND_LABELS: Record<LibraryItemKind, string> = {
  image: 'Image',
  video: 'Video',
  audio: 'Audio',
  canvas: 'Canvas',
  template: 'Templates',
}

const TAB_KINDS: Record<LibraryTab, LibraryItemKind[]> = {
  works: ['image', 'video', 'canvas'],
  materials: ['image', 'video', 'audio'],
  favorites: ['image', 'video', 'audio', 'canvas', 'template'],
}

type LibraryToolbarProps = {
  tab: LibraryTab
  filters: LibraryFilters
  onFiltersChange: (filters: LibraryFilters) => void
  /** Models that produced the listed works. */
  models: string[]
  layout: LibraryLayout
  onLayoutChange: (layout: LibraryLayout) => void
  selecting: boolean
  onSelectingChange: (selecting: boolean) => void
}

/** Search, filters, sort, view switch and the entry to batch selection. */
export function LibraryToolbar(props: LibraryToolbarProps) {
  const { t } = useTranslation()
  const filters = props.filters
  const change = (patch: Partial<LibraryFilters>) =>
    props.onFiltersChange({ ...filters, ...patch })

  return (
    <div className='flex flex-wrap items-center gap-2'>
      <div className='relative min-w-40 flex-1'>
        <Search
          aria-hidden='true'
          className='text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2'
        />
        <Input
          type='search'
          className='pl-8'
          value={filters.query}
          onChange={(event) => change({ query: event.target.value })}
          placeholder={t('Search by name or prompt')}
          aria-label={t('Search assets')}
        />
      </div>
      <NativeSelect
        aria-label={t('Type')}
        value={filters.type}
        onChange={(event) =>
          change({ type: event.target.value as LibraryFilters['type'] })
        }
      >
        <NativeSelectOption value='all'>{t('All types')}</NativeSelectOption>
        {TAB_KINDS[props.tab].map((kind) => (
          <NativeSelectOption key={kind} value={kind}>
            {t(KIND_LABELS[kind])}
          </NativeSelectOption>
        ))}
      </NativeSelect>
      {props.tab === 'works' ? (
        <>
          <NativeSelect
            aria-label={t('Model')}
            className='max-w-40'
            value={filters.model}
            onChange={(event) => change({ model: event.target.value })}
          >
            <NativeSelectOption value=''>{t('All models')}</NativeSelectOption>
            {props.models.map((model) => (
              <NativeSelectOption key={model} value={model}>
                {model}
              </NativeSelectOption>
            ))}
          </NativeSelect>
          <NativeSelect
            aria-label={t('Time')}
            value={filters.time}
            onChange={(event) =>
              change({ time: event.target.value as LibraryTimeRange })
            }
          >
            <NativeSelectOption value='all'>{t('All time')}</NativeSelectOption>
            <NativeSelectOption value='today'>{t('Today')}</NativeSelectOption>
            <NativeSelectOption value='7d'>
              {t('Last 7 days')}
            </NativeSelectOption>
            <NativeSelectOption value='30d'>
              {t('Last 30 days')}
            </NativeSelectOption>
          </NativeSelect>
        </>
      ) : null}
      <NativeSelect
        aria-label={t('Sort')}
        value={filters.sort}
        onChange={(event) =>
          change({ sort: event.target.value as LibrarySort })
        }
      >
        <NativeSelectOption value='newest'>{t('Newest')}</NativeSelectOption>
        <NativeSelectOption value='oldest'>{t('Oldest')}</NativeSelectOption>
        <NativeSelectOption value='name'>{t('Name')}</NativeSelectOption>
      </NativeSelect>
      <div className='flex items-center gap-1'>
        <Button
          type='button'
          variant={props.layout === 'grid' ? 'secondary' : 'ghost'}
          size='icon-sm'
          aria-label={t('Grid view')}
          aria-pressed={props.layout === 'grid'}
          onClick={() => props.onLayoutChange('grid')}
        >
          <LayoutGrid aria-hidden='true' />
        </Button>
        <Button
          type='button'
          variant={props.layout === 'list' ? 'secondary' : 'ghost'}
          size='icon-sm'
          aria-label={t('List view')}
          aria-pressed={props.layout === 'list'}
          onClick={() => props.onLayoutChange('list')}
        >
          <List aria-hidden='true' />
        </Button>
        <Button
          type='button'
          variant={props.selecting ? 'secondary' : 'outline'}
          size='sm'
          aria-pressed={props.selecting}
          onClick={() => props.onSelectingChange(!props.selecting)}
        >
          {props.selecting ? t('Done') : t('Select')}
        </Button>
      </div>
    </div>
  )
}
