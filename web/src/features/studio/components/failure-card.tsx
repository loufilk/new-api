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
import { CircleAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { useStudioActions } from '../lib/actions'
import { canRetryStudioTask, retryStudioTask } from '../lib/task-runner'
import { STUDIO_TASK_STATUS_LABELS } from '../lib/task-status'
import { useStudioTaskStore } from '../stores/task-store'
import type { StudioTask } from '../types'

type FailureCardProps = {
  task: StudioTask
}

/** A failed task: why it failed and what the user can do about it. */
export function FailureCard(props: FailureCardProps) {
  const { t } = useTranslation()
  const actions = useStudioActions()
  const task = props.task

  return (
    <article className='border-destructive/40 bg-card flex min-w-0 flex-col gap-2 rounded-lg border p-3'>
      <div className='flex items-center gap-1.5'>
        <CircleAlert
          aria-hidden='true'
          className='text-destructive size-4 shrink-0'
        />
        <h3 className='text-sm font-medium'>
          {t(STUDIO_TASK_STATUS_LABELS.failed)}
        </h3>
        <span className='text-muted-foreground truncate text-xs'>
          {task.recipe.model}
        </span>
      </div>
      <p className='truncate text-sm' title={task.recipe.prompt}>
        {task.recipe.prompt || t('No prompt')}
      </p>
      <p role='alert' className='text-destructive text-sm break-words'>
        {t(task.error || 'Generation failed')}
      </p>
      {task.billingReview ? (
        <p className='text-muted-foreground text-xs'>
          {t('Billing is under review; retrying is not free.')}
        </p>
      ) : null}
      <div className='flex flex-wrap gap-2'>
        {canRetryStudioTask(task) ? (
          <Button
            type='button'
            size='sm'
            variant='outline'
            onClick={() => retryStudioTask(task.id)}
          >
            {t('Retry')}
          </Button>
        ) : null}
        <Button
          type='button'
          size='sm'
          variant='outline'
          onClick={() => actions.remake(task.recipe)}
        >
          {t('Edit and resubmit')}
        </Button>
        <Button
          type='button'
          size='sm'
          variant='ghost'
          onClick={() => useStudioTaskStore.getState().removeTasks([task.id])}
        >
          {t('Dismiss')}
        </Button>
      </div>
    </article>
  )
}
