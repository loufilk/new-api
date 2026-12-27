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

import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

import type { GroupNoticeLevel, GroupsData } from './api'
import { groupName } from './group-incident'

const LEVEL: Record<GroupNoticeLevel, { label: string; dot: string }> = {
  info: { label: 'For information', dot: 'bg-muted-foreground' },
  degraded: { label: 'Unstable', dot: 'bg-amber-500' },
  down: { label: 'Not working', dot: 'bg-destructive' },
}

/** Groups customers are being warned about, with the way out next to each. */
export function GroupProblems(props: {
  data: GroupsData
  onEdit: (name: string) => void
  onRecover: (name: string) => void
}) {
  const { t } = useTranslation()
  const problems = props.data.groups.flatMap((group) => {
    const notice = props.data.notices?.[group.name]
    return notice ? [{ group, notice }] : []
  })
  if (problems.length === 0) return null

  return (
    <ul
      aria-label={t('Groups with a notice')}
      className='bg-card divide-y rounded-xl border'
    >
      {problems.map(({ group, notice }) => (
        <li
          key={group.name}
          className='flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3'
        >
          <span
            aria-hidden='true'
            className={cn(
              'size-2 shrink-0 rounded-full',
              LEVEL[notice.level].dot
            )}
          />
          <div className='min-w-0 flex-1 basis-60'>
            <p className='text-sm font-medium'>
              {groupName(group)}
              <span className='text-muted-foreground font-normal'>
                {' · '}
                {t(LEVEL[notice.level].label)}
              </span>
            </p>
            <p className='text-muted-foreground text-sm [overflow-wrap:anywhere]'>
              {notice.message}
            </p>
          </div>
          <div className='flex gap-2'>
            <Button
              size='sm'
              variant='ghost'
              aria-label={t('Edit notice for {{group}}', {
                group: groupName(group),
              })}
              onClick={() => props.onEdit(group.name)}
            >
              {t('Edit')}
            </Button>
            <Button
              size='sm'
              variant='outline'
              aria-label={t('{{group}} is back to normal', {
                group: groupName(group),
              })}
              onClick={() => props.onRecover(group.name)}
            >
              {t('Back to normal')}
            </Button>
          </div>
        </li>
      ))}
    </ul>
  )
}
