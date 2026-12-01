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
import { Link } from '@tanstack/react-router'
import { FolderOpen, SearchX, Star } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { Button } from '@/components/ui/button'

import { AssetPreviewDialog } from '../../components/asset-preview-dialog'
import { RenameDialog } from '../../components/rename-dialog'
import { useStudioAssetStore } from '../../stores/asset-store'
import { useStudioCanvasStore } from '../../stores/canvas-store'
import { useStudioPreferencesStore } from '../../stores/preferences-store'
import { STUDIO_TEMPLATES } from '../../templates/data'
import {
  collectFavorites,
  collectMaterials,
  collectWorks,
  DEFAULT_LIBRARY_FILTERS,
  filterLibraryItems,
  libraryModels,
  sortLibraryItems,
  type LibraryFilters,
  type LibraryItem,
} from '../lib/library'
import { BatchBar } from './batch-bar'
import { LibraryItems } from './library-items'
import {
  LibraryToolbar,
  type LibraryLayout,
  type LibraryTab,
} from './library-toolbar'
import { MaterialUpload } from './material-upload'

/** New-user state of "作品": nothing to list yet, so point at the editors. */
function WorksEmptyState() {
  const { t } = useTranslation()
  return (
    <EmptyState
      icon={FolderOpen}
      title={t('No works yet')}
      description={t('Images, videos and canvases you create are kept here.')}
      action={
        <div className='flex flex-wrap justify-center gap-2'>
          <Button render={<Link to='/studio/image' />}>
            {t('Create an image')}
          </Button>
          <Button variant='outline' render={<Link to='/studio/video' />}>
            {t('Create a video')}
          </Button>
        </div>
      }
    />
  )
}

/** One of the tabs 作品 / 素材 / 收藏. Remounted per tab, so state resets. */
export function LibraryView(props: { tab: LibraryTab }) {
  const { t } = useTranslation()
  const assets = useStudioAssetStore((state) => state.assets)
  const canvases = useStudioCanvasStore((state) => state.canvases)
  const favoriteTemplates = useStudioPreferencesStore(
    (state) => state.favoriteTemplates
  )
  const [filters, setFilters] = useState<LibraryFilters>(
    DEFAULT_LIBRARY_FILTERS
  )
  const [layout, setLayout] = useState<LibraryLayout>('grid')
  const [selecting, setSelecting] = useState(false)
  const [selected, setSelected] = useState<string[]>([])
  const [previewId, setPreviewId] = useState<string | null>(null)
  const [renameId, setRenameId] = useState<string | null>(null)
  // "Today" and "last 7 days" are measured from when the tab was opened.
  const [now] = useState(() => Date.now())

  let all: LibraryItem[]
  if (props.tab === 'works') {
    all = collectWorks(assets, canvases)
  } else if (props.tab === 'materials') {
    all = collectMaterials(assets)
  } else {
    all = collectFavorites(
      assets,
      canvases,
      STUDIO_TEMPLATES,
      favoriteTemplates
    )
  }
  const translate = (key: string) => t(key)
  const visible = sortLibraryItems(
    filterLibraryItems(all, filters, now, translate),
    filters.sort,
    translate
  )
  const selectable = visible.filter((item) => item.type !== 'template')
  const findAsset = (id: string | null) =>
    assets.find((asset) => asset.id === id && !asset.deletedAt) ?? null

  const renaming = findAsset(renameId)

  return (
    <div className='flex flex-col gap-3'>
      {props.tab === 'materials' ? (
        <MaterialUpload empty={all.length === 0} />
      ) : null}
      {props.tab === 'works' && all.length === 0 ? <WorksEmptyState /> : null}
      {props.tab === 'favorites' && all.length === 0 ? (
        <EmptyState
          icon={Star}
          title={t('No favorites yet')}
          description={t(
            'Works, materials, canvases and templates you favorite appear here.'
          )}
        />
      ) : null}
      {all.length > 0 ? (
        <>
          <LibraryToolbar
            tab={props.tab}
            filters={filters}
            onFiltersChange={setFilters}
            models={libraryModels(all)}
            layout={layout}
            onLayoutChange={setLayout}
            selecting={selecting}
            onSelectingChange={(next) => {
              setSelecting(next)
              setSelected([])
            }}
          />
          {selecting ? (
            <BatchBar
              items={selectable}
              selected={selected}
              onSelectedChange={setSelected}
              favorite={props.tab !== 'favorites'}
            />
          ) : null}
          {visible.length === 0 ? (
            <EmptyState
              icon={SearchX}
              title={t('Nothing matches')}
              description={t('Try another keyword or clear the filters.')}
              action={
                <Button
                  variant='outline'
                  onClick={() => setFilters(DEFAULT_LIBRARY_FILTERS)}
                >
                  {t('Clear filters')}
                </Button>
              }
            />
          ) : (
            <LibraryItems
              items={visible}
              layout={layout}
              selecting={selecting}
              selected={selected}
              onSelectedChange={setSelected}
              onPreview={(asset) => setPreviewId(asset.id)}
              onRename={(asset) => setRenameId(asset.id)}
            />
          )}
        </>
      ) : null}
      <AssetPreviewDialog
        asset={findAsset(previewId)}
        onClose={() => setPreviewId(null)}
      />
      <RenameDialog
        open={renaming !== null}
        title={t('Rename')}
        label={t('Name')}
        name={renaming?.name ?? ''}
        maxLength={120}
        onRename={(name) => {
          if (renaming) {
            useStudioAssetStore.getState().renameAsset(renaming.id, name)
          }
        }}
        onClose={() => setRenameId(null)}
      />
    </div>
  )
}
