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
import { ListChecks } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { StatusBadge } from '@/components/status-badge'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Progress } from '@/components/ui/progress'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from '@/components/ui/sheet'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { formatUseTime } from '@/lib/format'

import { AssetMedia } from '../components/asset-media'
import { getStudioDeviceId } from '../lib/device'
import {
  canRetryStudioTask,
  cancelStudioTask,
  retryStudioTask,
} from '../lib/task-runner'
import { useStudioStorageStore } from '../storage/studio-db'
import { useStudioAssetStore } from '../stores/asset-store'
import { useStudioShellStore } from '../stores/shell-store'
import { isStudioTaskActive, useStudioTaskStore } from '../stores/task-store'
import type { StudioTask, StudioTaskStatus } from '../types'

type TaskFilter = 'all' | 'active' | 'done' | 'failed'

const STATUS_LABELS: Record<StudioTaskStatus, string> = {
  queued: 'Queued',
  running: 'Generating',
  succeeded: 'Completed',
  failed: 'Failed',
  canceled: 'Canceled',
}

const STATUS_VARIANTS: Record<
  StudioTaskStatus,
  'neutral' | 'info' | 'success' | 'danger'
> = {
  queued: 'neutral',
  running: 'info',
  succeeded: 'success',
  failed: 'danger',
  canceled: 'neutral',
}

function matches(task: StudioTask, filter: TaskFilter): boolean {
  if (filter === 'active') return isStudioTaskActive(task)
  if (filter === 'done') return task.status === 'succeeded'
  if (filter === 'failed') return task.status === 'failed'
  return true
}

function TaskRow(props: {
  task: StudioTask
  /** Another device of the account runs this task. */
  foreign: boolean
  now: number
  onViewResult: () => void
}) {
  const { t } = useTranslation()
  const task = props.task
  const thumbnail = useStudioAssetStore((state) =>
    state.assets.find((asset) => asset.id === task.assetIds[0])
  )
  const elapsed =
    task.startedAt === undefined
      ? null
      : ((task.finishedAt ?? Math.max(props.now, task.startedAt)) -
          task.startedAt) /
        1000

  return (
    <li className='flex gap-3 rounded-lg border p-2'>
      <div className='bg-muted size-14 shrink-0 overflow-hidden rounded-md'>
        {thumbnail ? <AssetMedia asset={thumbnail} /> : null}
      </div>
      <div className='flex min-w-0 flex-1 flex-col gap-1'>
        <div className='flex flex-wrap items-center gap-1.5'>
          <Badge variant='outline'>
            {task.recipe.kind === 'image' ? t('Image') : t('Video')}
          </Badge>
          <StatusBadge
            label={t(STATUS_LABELS[task.status])}
            variant={STATUS_VARIANTS[task.status]}
            copyable={false}
          />
          <span className='text-muted-foreground truncate text-xs'>
            {task.recipe.model}
          </span>
        </div>
        <p className='truncate text-sm' title={task.recipe.prompt}>
          {task.recipe.prompt || t('No prompt')}
        </p>
        {task.status === 'running' && task.progress ? (
          <Progress value={task.progress} aria-label={t('Progress')} />
        ) : null}
        {task.status === 'failed' && task.error ? (
          <p className='text-destructive text-xs break-words'>
            {t(task.error)}
          </p>
        ) : null}
        {props.foreign && isStudioTaskActive(task) ? (
          <p className='text-muted-foreground text-xs'>
            {t('Running on another device')}
          </p>
        ) : null}
        {task.billingReview ? (
          <p className='text-muted-foreground text-xs'>
            {t('Billing is under review; retrying is not free.')}
          </p>
        ) : null}
        <div className='text-muted-foreground flex flex-wrap items-center gap-x-3 text-xs'>
          {elapsed !== null ? (
            <span>
              {t('Elapsed {{time}}', { time: formatUseTime(elapsed) })}
            </span>
          ) : null}
          <span>
            {task.estimatedCost
              ? t('Estimated {{cost}}', { cost: task.estimatedCost })
              : t('Billed by usage')}
          </span>
          <span className='ms-auto flex gap-1'>
            {task.status === 'succeeded' ? (
              <Button size='xs' variant='outline' onClick={props.onViewResult}>
                {t('View result')}
              </Button>
            ) : null}
            {task.status === 'queued' && !props.foreign ? (
              <Button
                size='xs'
                variant='outline'
                onClick={() => cancelStudioTask(task.id)}
              >
                {t('Cancel')}
              </Button>
            ) : null}
            {canRetryStudioTask(task) ? (
              <Button
                size='xs'
                variant='outline'
                onClick={() => retryStudioTask(task.id)}
              >
                {t('Retry')}
              </Button>
            ) : null}
          </span>
        </div>
      </div>
    </li>
  )
}

/** Top-right "任务": the single place where generation progress is shown. */
export function TaskPanel() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const tasks = useStudioTaskStore((state) => state.tasks)
  const open = useStudioShellStore((state) => state.taskPanelOpen)
  const setOpen = useStudioShellStore((state) => state.setTaskPanelOpen)
  const remote = useStudioStorageStore((state) => state.mode === 'remote')
  const [filter, setFilter] = useState<TaskFilter>('all')
  const activeCount = tasks.filter(isStudioTaskActive).length
  const visible = tasks.filter((task) => matches(task, filter))
  const deviceId = getStudioDeviceId()
  // Ticks while the panel shows running tasks, so elapsed time stays current.
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!open || activeCount === 0) return
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [open, activeCount])

  const viewResult = (task: StudioTask) => {
    setOpen(false)
    if (task.origin.page === 'canvas' && task.origin.canvasId) {
      void navigate({
        to: '/studio/canvas/$canvasId',
        params: { canvasId: task.origin.canvasId },
      })
      return
    }
    void navigate({
      to: task.recipe.kind === 'image' ? '/studio/image' : '/studio/video',
    })
  }

  return (
    <Sheet open={open} onOpenChange={setOpen}>
      <SheetTrigger
        render={
          <Button
            type='button'
            variant='ghost'
            size='sm'
            data-tour='tasks'
            className='relative'
          />
        }
      >
        <ListChecks aria-hidden='true' />
        <span className='hidden sm:inline'>{t('Tasks')}</span>
        <span className='sr-only sm:hidden'>{t('Tasks')}</span>
        {activeCount > 0 ? (
          <Badge
            className='h-4 min-w-4 px-1 text-[10px] tabular-nums'
            aria-label={t('{{count}} in progress', { count: activeCount })}
          >
            {activeCount}
          </Badge>
        ) : null}
      </SheetTrigger>
      <SheetContent className='flex w-full flex-col gap-3 sm:max-w-md'>
        <SheetHeader>
          <SheetTitle>{t('Tasks')}</SheetTitle>
          <SheetDescription>
            {remote
              ? t('Generation progress and results for your account.')
              : t('Generation progress and results for this browser.')}
          </SheetDescription>
        </SheetHeader>
        <div className='flex min-h-0 flex-1 flex-col gap-3 px-4 pb-4'>
          <Tabs
            value={filter}
            onValueChange={(value) => setFilter(value as TaskFilter)}
          >
            <TabsList className='grid w-full grid-cols-4'>
              <TabsTrigger value='all'>{t('All')}</TabsTrigger>
              <TabsTrigger value='active'>{t('In progress')}</TabsTrigger>
              <TabsTrigger value='done'>{t('Completed')}</TabsTrigger>
              <TabsTrigger value='failed'>{t('Failed')}</TabsTrigger>
            </TabsList>
          </Tabs>
          {visible.length === 0 ? (
            <EmptyState
              icon={ListChecks}
              title={t('No tasks')}
              description={t(
                'Tasks you start in Image, Video or Canvas show up here.'
              )}
              className='min-h-48'
            />
          ) : (
            <ul className='flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto'>
              {visible.map((task) => (
                <TaskRow
                  key={task.id}
                  task={task}
                  foreign={
                    task.deviceId !== undefined && task.deviceId !== deviceId
                  }
                  now={now}
                  onViewResult={() => viewResult(task)}
                />
              ))}
            </ul>
          )}
        </div>
      </SheetContent>
    </Sheet>
  )
}
