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
import { memo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { useAnnouncements } from '@/features/dashboard/hooks/use-status-data'
import { getPreviewText } from '@/features/dashboard/lib'
import type { AnnouncementItem } from '@/features/dashboard/types'
import { getAnnouncementColorClass } from '@/lib/colors'
import { formatDateTimeObject } from '@/lib/time'
import { cn } from '@/lib/utils'

import { PanelWrapper } from '../ui/panel-wrapper'
import { AnnouncementDetailModal } from './announcement-detail-dialog'

const RECENT_COUNT = 3

const AnnouncementStatusDot = memo(function AnnouncementStatusDot(props: {
  type?: string
}) {
  return (
    <span
      className={cn(
        'mt-2 inline-block size-2 shrink-0 rounded-full',
        getAnnouncementColorClass(props.type)
      )}
    />
  )
})

export function AnnouncementsPanel() {
  const { t } = useTranslation()
  const { items: list, loading } = useAnnouncements()
  const [selectedAnnouncement, setSelectedAnnouncement] =
    useState<AnnouncementItem | null>(null)
  const [isDialogOpen, setIsDialogOpen] = useState(false)

  const handleAnnouncementClick = (item: AnnouncementItem) => {
    setSelectedAnnouncement(item)
    setIsDialogOpen(true)
  }

  return (
    <PanelWrapper
      title={t('Announcements')}
      loading={loading}
      empty={!list.length}
      emptyMessage={t('No announcements at this time')}
      height='h-40'
      contentClassName='p-0 sm:p-0'
    >
      <ul className='divide-border/70 divide-y border-t'>
        {list
          .slice(0, RECENT_COUNT)
          .map((item: AnnouncementItem, index: number) => (
            <li key={item.id ?? `announcement-${index}`}>
              <button
                type='button'
                onClick={() => handleAnnouncementClick(item)}
                className='hover:bg-muted/50 focus-visible:ring-ring/50 flex w-full items-start gap-3 px-4 py-3 text-start transition-colors outline-none focus-visible:ring-2 focus-visible:ring-inset sm:px-5'
              >
                <AnnouncementStatusDot type={item.type} />
                <span className='min-w-0 flex-1 space-y-0.5'>
                  <span className='line-clamp-2 block text-sm leading-6'>
                    {getPreviewText(item.content) || t('Announcements')}
                  </span>
                  {item.publishDate && (
                    <time className='text-muted-foreground block text-xs'>
                      {formatDateTimeObject(new Date(item.publishDate))}
                    </time>
                  )}
                </span>
              </button>
            </li>
          ))}
      </ul>
      {list.length > RECENT_COUNT && (
        <Link
          to='/changelog'
          className='text-muted-foreground hover:text-foreground focus-visible:ring-ring/50 block border-t px-4 py-2.5 text-xs transition-colors outline-none focus-visible:ring-2 focus-visible:ring-inset sm:px-5'
        >
          {t('See all updates')}
        </Link>
      )}

      <AnnouncementDetailModal
        open={isDialogOpen}
        onOpenChange={setIsDialogOpen}
        announcement={selectedAnnouncement}
      />
    </PanelWrapper>
  )
}
