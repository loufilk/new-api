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
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Progress } from '@/components/ui/progress'

import { useStudioActions } from '../../lib/actions'
import {
  cancelStudioTask,
  canRetryStudioTask,
  retryStudioTask,
} from '../../lib/task-runner'
import { useStudioTaskStore } from '../../stores/task-store'
import type { StudioTask } from '../../types'

type VideoTaskRowProps = {
  task: StudioTask
}

/** A queued, running or failed video task shown above the results. */
export function VideoTaskRow(props: VideoTaskRowProps) {
  const { t } = useTranslation()
  const actions = useStudioActions()
  const removeTasks = useStudioTaskStore((state) => state.removeTasks)
  const task = props.task
  const failed = task.status === 'failed'

  let label = t('Queued')
  if (task.status === 'running') label = t('Generating')
  if (failed) label = t('Failed')

  return (
    <li className='bg-card flex min-w-0 flex-col gap-1.5 rounded-lg border p-3'>
      <div className='flex min-w-0 flex-wrap items-center gap-1.5'>
        <StatusBadge
          label={label}
          variant={failed ? 'danger' : 'info'}
          copyable={false}
        />
        <span className='text-muted-foreground min-w-0 truncate text-xs'>
          {task.recipe.model}
        </span>
      </div>
      <p className='truncate text-sm' title={task.recipe.prompt}>
        {task.recipe.prompt || t('No prompt')}
      </p>
      {task.status === 'running' && task.progress ? (
        <Progress value={task.progress} aria-label={t('Progress')} />
      ) : null}
      {failed ? (
        <p role='alert' className='text-destructive text-xs break-words'>
          {t(task.error ?? 'Generation failed')}
        </p>
      ) : null}
      {task.billingReview ? (
        <p className='text-muted-foreground text-xs'>
          {t('Billing is under review; retrying is not free.')}
        </p>
      ) : null}
      <div className='flex flex-wrap gap-1.5'>
        {task.status === 'queued' ? (
          <Button
            size='xs'
            variant='outline'
            onClick={() => cancelStudioTask(task.id)}
          >
            {t('Cancel')}
          </Button>
        ) : null}
        {failed && canRetryStudioTask(task) ? (
          <Button
            size='xs'
            variant='outline'
            onClick={() => retryStudioTask(task.id)}
          >
            {t('Retry')}
          </Button>
        ) : null}
        {failed && !canRetryStudioTask(task) ? (
          <Button
            size='xs'
            variant='outline'
            onClick={() => actions.remake(task.recipe)}
          >
            {t('Edit and resubmit')}
          </Button>
        ) : null}
        {failed ? (
          <Button
            size='xs'
            variant='ghost'
            onClick={() => removeTasks([task.id])}
          >
            {t('Dismiss')}
          </Button>
        ) : null}
      </div>
    </li>
  )
}
