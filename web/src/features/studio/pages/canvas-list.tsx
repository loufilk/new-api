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
import { LayoutTemplate, Plus, Workflow } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { EmptyState } from '@/components/empty-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'

import { CanvasCard } from '../canvas/components/canvas-card'
import { StudioPageHeader } from '../components/page-header'
import { RenameDialog } from '../components/rename-dialog'
import { useStudioCanvasStore } from '../stores/canvas-store'
import type { StudioCanvas } from '../types'

export function StudioCanvasListPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const hydrated = useStudioCanvasStore((state) => state.hydrated)
  const canvases = useStudioCanvasStore((state) => state.canvases)
  const [renaming, setRenaming] = useState<StudioCanvas | null>(null)
  const [trashing, setTrashing] = useState<StudioCanvas | null>(null)
  const recent = canvases
    .filter((canvas) => !canvas.deletedAt)
    .sort((a, b) => b.updatedAt - a.updatedAt)

  const open = (canvasId: string) =>
    void navigate({ to: '/studio/canvas/$canvasId', params: { canvasId } })

  const create = () =>
    open(
      useStudioCanvasStore
        .getState()
        .createCanvas({ name: t('Untitled canvas') }).id
    )

  const fromTemplate = () =>
    void navigate({ to: '/studio/templates', search: { tab: 'canvas' } })

  return (
    <div className='mx-auto flex w-full max-w-6xl min-w-0 flex-col gap-4 p-3 sm:p-6'>
      <StudioPageHeader section='canvas' title={t('Canvas')}>
        <Button variant='outline' onClick={fromTemplate}>
          <LayoutTemplate aria-hidden='true' />
          {t('Start from a template')}
        </Button>
        <Button onClick={create}>
          <Plus aria-hidden='true' />
          {t('New blank canvas')}
        </Button>
      </StudioPageHeader>
      <section
        aria-labelledby='studio-recent-canvases'
        className='flex flex-col gap-3'
      >
        <h2 id='studio-recent-canvases' className='text-base font-medium'>
          {t('Recent canvases')}
        </h2>
        {hydrated ? null : <LoadingState />}
        {hydrated && recent.length === 0 ? (
          <EmptyState
            icon={Workflow}
            bordered
            title={t('No canvases yet')}
            description={t(
              'Lay out text, images and videos as nodes, connect them as references, and generate on any node.'
            )}
            action={
              <Button onClick={create}>
                <Plus aria-hidden='true' />
                {t('New blank canvas')}
              </Button>
            }
          />
        ) : null}
        {recent.length > 0 ? (
          <ul className='grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4'>
            {recent.map((canvas) => (
              <li key={canvas.id} className='min-w-0'>
                <CanvasCard
                  canvas={canvas}
                  onOpen={() => open(canvas.id)}
                  onRename={() => setRenaming(canvas)}
                  onDuplicate={() =>
                    useStudioCanvasStore
                      .getState()
                      .duplicateCanvas(
                        canvas.id,
                        t('{{name}} copy', { name: canvas.name })
                      )
                  }
                  onTrash={() => setTrashing(canvas)}
                />
              </li>
            ))}
          </ul>
        ) : null}
      </section>
      <RenameDialog
        open={renaming !== null}
        title={t('Rename canvas')}
        label={t('Canvas name')}
        name={renaming?.name ?? ''}
        maxLength={80}
        onRename={(name) => {
          if (renaming) {
            useStudioCanvasStore.getState().renameCanvas(renaming.id, name)
          }
        }}
        onClose={() => setRenaming(null)}
      />
      <ConfirmDialog
        open={trashing !== null}
        onOpenChange={(next) => {
          if (!next) setTrashing(null)
        }}
        title={t('Move to recycle bin')}
        desc={t(
          '"{{name}}" moves to the recycle bin. You can restore it from Assets.',
          {
            name: trashing?.name ?? '',
          }
        )}
        confirmText={t('Move to recycle bin')}
        destructive
        handleConfirm={() => {
          if (trashing) {
            useStudioCanvasStore.getState().moveToTrash([trashing.id])
          }
          setTrashing(null)
        }}
      />
    </div>
  )
}
