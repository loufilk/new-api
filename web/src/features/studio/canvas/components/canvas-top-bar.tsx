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
import { ArrowLeft, Redo2, Undo2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { cn } from '@/lib/utils'

import type { CanvasSaveStatus } from '../hooks/use-canvas-editor'

const STATUS_LABELS: Record<CanvasSaveStatus, string> = {
  saving: 'Saving...',
  saved: 'Saved',
  error: 'Save failed',
}

type CanvasTopBarProps = {
  name: string
  status: CanvasSaveStatus
  canUndo: boolean
  canRedo: boolean
  /** Hides renaming, undo and redo. */
  readOnly: boolean
  onRename: (name: string) => void
  onUndo: () => void
  onRedo: () => void
}

export function CanvasTopBar(props: CanvasTopBarProps) {
  const { t } = useTranslation()
  // null: the field shows the stored name.
  const [draft, setDraft] = useState<string | null>(null)

  const commitName = () => {
    if (draft !== null && draft.trim() && draft.trim() !== props.name) {
      props.onRename(draft)
    }
    setDraft(null)
  }

  return (
    <header className='bg-background flex min-w-0 items-center gap-2 border-b px-2 py-1.5'>
      <Button
        variant='ghost'
        size='icon-sm'
        aria-label={t('Back to canvases')}
        title={t('Back to canvases')}
        render={<Link to='/studio/canvas' />}
      >
        <ArrowLeft aria-hidden='true' />
      </Button>
      {props.readOnly ? (
        <h1 className='min-w-0 flex-1 truncate text-sm font-medium'>
          {props.name}
        </h1>
      ) : (
        <Input
          aria-label={t('Canvas name')}
          className='hover:border-input h-7 max-w-64 min-w-0 flex-1 border-transparent bg-transparent text-sm font-medium shadow-none'
          value={draft ?? props.name}
          maxLength={80}
          onChange={(event) => setDraft(event.target.value)}
          onBlur={commitName}
          onKeyDown={(event) => {
            if (event.key === 'Enter') event.currentTarget.blur()
            if (event.key === 'Escape') setDraft(null)
          }}
        />
      )}
      <span
        role='status'
        className={cn(
          'text-muted-foreground shrink-0 text-xs',
          props.status === 'error' && 'text-destructive'
        )}
      >
        {t(STATUS_LABELS[props.status])}
      </span>
      {props.readOnly ? null : (
        <div className='ms-auto flex shrink-0 items-center gap-1'>
          <Button
            variant='ghost'
            size='icon-sm'
            aria-label={t('Undo')}
            title={t('Undo')}
            disabled={!props.canUndo}
            onClick={props.onUndo}
          >
            <Undo2 aria-hidden='true' />
          </Button>
          <Button
            variant='ghost'
            size='icon-sm'
            aria-label={t('Redo')}
            title={t('Redo')}
            disabled={!props.canRedo}
            onClick={props.onRedo}
          >
            <Redo2 aria-hidden='true' />
          </Button>
        </div>
      )}
    </header>
  )
}
