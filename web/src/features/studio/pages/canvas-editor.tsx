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
import { Link, useParams } from '@tanstack/react-router'
import { ReactFlowProvider } from '@xyflow/react'
import { Workflow } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'

import { CanvasEditor } from '../canvas/components/canvas-editor'
import { useStudioStorageStore } from '../storage/studio-db'
import { useStudioCanvasStore } from '../stores/canvas-store'

export function StudioCanvasEditorPage() {
  const { t } = useTranslation()
  const params = useParams({ from: '/studio/canvas/$canvasId' })
  const hydrated = useStudioCanvasStore((state) => state.hydrated)
  const remote = useStudioStorageStore((state) => state.mode === 'remote')
  const available = useStudioCanvasStore((state) =>
    state.canvases.some(
      (canvas) => canvas.id === params.canvasId && !canvas.deletedAt
    )
  )

  if (!hydrated) return <LoadingState className='h-full' />
  if (!available) {
    return (
      <EmptyState
        icon={Workflow}
        className='h-full'
        title={t('Canvas not found')}
        description={
          remote
            ? t(
                'This canvas does not exist in your account, or it is in the recycle bin.'
              )
            : t(
                'This canvas does not exist in this browser, or it is in the recycle bin.'
              )
        }
        action={
          <Button render={<Link to='/studio/canvas' />}>
            {t('Back to canvases')}
          </Button>
        }
      />
    )
  }
  return (
    <ReactFlowProvider key={params.canvasId}>
      <CanvasEditor canvasId={params.canvasId} />
    </ReactFlowProvider>
  )
}
