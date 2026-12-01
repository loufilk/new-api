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
import { Trash2 } from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { EmptyState } from '@/components/empty-state'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'

import { STUDIO_TRASH_RETENTION_DAYS } from '../../constants'
import { useStudioAssetStore } from '../../stores/asset-store'
import { useStudioCanvasStore } from '../../stores/canvas-store'
import { collectTrash, selectionTargets } from '../lib/library'
import { TrashCard } from './trash-card'

/** "回收站": restore or permanently delete assets and canvases. */
export function TrashView() {
  const { t } = useTranslation()
  const selectAllId = useId()
  const assets = useStudioAssetStore((state) => state.assets)
  const canvases = useStudioCanvasStore((state) => state.canvases)
  const [selected, setSelected] = useState<string[]>([])
  /** Keys waiting for the permanent-delete confirmation. */
  const [pendingDelete, setPendingDelete] = useState<string[] | null>(null)
  const items = collectTrash(assets, canvases)
  const live = selected.filter((key) => items.some((item) => item.key === key))

  const restore = (keys: string[]) => {
    const targets = selectionTargets(items, keys)
    useStudioAssetStore
      .getState()
      .restore(targets.assets.map((asset) => asset.id))
    useStudioCanvasStore.getState().restore(targets.canvasIds)
    setSelected(selected.filter((key) => !keys.includes(key)))
  }

  const deleteForever = () => {
    const keys = pendingDelete ?? []
    const targets = selectionTargets(items, keys)
    void useStudioAssetStore
      .getState()
      .deleteForever(targets.assets.map((asset) => asset.id))
    void useStudioCanvasStore.getState().deleteForever(targets.canvasIds)
    setSelected(selected.filter((key) => !keys.includes(key)))
    setPendingDelete(null)
  }

  return (
    <section
      className='flex flex-col gap-3'
      aria-labelledby='studio-trash-title'
    >
      <div>
        <h2 id='studio-trash-title' className='text-base font-semibold'>
          {t('Recycle bin')}
        </h2>
        {typeof STUDIO_TRASH_RETENTION_DAYS === 'number' ? (
          <p className='text-muted-foreground text-sm'>
            {t(
              'Items are deleted permanently after {{days}} days in the recycle bin.',
              {
                days: STUDIO_TRASH_RETENTION_DAYS,
              }
            )}
          </p>
        ) : null}
      </div>
      {items.length === 0 ? (
        <EmptyState
          icon={Trash2}
          title={t('The recycle bin is empty')}
          description={t('Items you move to the recycle bin appear here.')}
        />
      ) : (
        <>
          <div className='bg-muted/50 flex flex-wrap items-center gap-2 rounded-lg border p-2'>
            <Checkbox
              id={selectAllId}
              checked={live.length === items.length}
              onCheckedChange={(checked) =>
                setSelected(
                  checked === true ? items.map((item) => item.key) : []
                )
              }
            />
            <Label htmlFor={selectAllId}>{t('Select all')}</Label>
            <span className='text-muted-foreground text-sm tabular-nums'>
              {t('{{count}} selected', { count: live.length })}
            </span>
            <div className='ms-auto flex flex-wrap gap-2'>
              <Button
                type='button'
                variant='outline'
                size='sm'
                disabled={live.length === 0}
                onClick={() => restore(live)}
              >
                {t('Restore selected')}
              </Button>
              <Button
                type='button'
                variant='destructive'
                size='sm'
                disabled={live.length === 0}
                onClick={() => setPendingDelete(live)}
              >
                {t('Delete selected permanently')}
              </Button>
            </div>
          </div>
          <ul className='grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5'>
            {items.map((item) => (
              <li key={item.key} className='min-w-0'>
                <TrashCard
                  item={item}
                  selected={live.includes(item.key)}
                  onSelectedChange={(checked) =>
                    setSelected(
                      checked
                        ? [...live, item.key]
                        : live.filter((key) => key !== item.key)
                    )
                  }
                  onRestore={() => restore([item.key])}
                  onDelete={() => setPendingDelete([item.key])}
                />
              </li>
            ))}
          </ul>
        </>
      )}
      <ConfirmDialog
        open={pendingDelete !== null}
        onOpenChange={(open) => {
          if (!open) setPendingDelete(null)
        }}
        title={t('Delete permanently?')}
        desc={t(
          '{{count}} item(s) will be deleted for good. This cannot be undone.',
          { count: pendingDelete?.length ?? 0 }
        )}
        destructive
        confirmText={t('Delete permanently')}
        handleConfirm={deleteForever}
      />
    </section>
  )
}
