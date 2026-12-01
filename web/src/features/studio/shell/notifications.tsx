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
import { Bell } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { NotificationPopover } from '@/components/notification-popover'
import { Button } from '@/components/ui/button'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { useNotifications } from '@/hooks/use-notifications'
import { toIntlLocale } from '@/i18n/languages'
import { formatTimestampRelative } from '@/lib/format'

import { useStudioNotificationStore } from '../stores/notification-store'
import { useStudioShellStore } from '../stores/shell-store'

/**
 * Bell in the top right: task results and top-ups recorded by the studio,
 * plus the system announcements published on the main site.
 */
export function StudioNotifications() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [open, setOpen] = useState(false)
  const items = useStudioNotificationStore((state) => state.notifications)
  const markAllRead = useStudioNotificationStore((state) => state.markAllRead)
  const clear = useStudioNotificationStore((state) => state.clear)
  const setTaskPanelOpen = useStudioShellStore(
    (state) => state.setTaskPanelOpen
  )
  const system = useNotifications({ autoOpen: false })
  const unread = items.some((item) => !item.read) || system.unreadCount > 0

  return (
    <>
      <Popover
        open={open}
        onOpenChange={(next) => {
          setOpen(next)
          if (!next) markAllRead()
        }}
      >
        <PopoverTrigger
          render={
            <Button
              type='button'
              variant='ghost'
              size='icon'
              className='relative'
              aria-label={
                unread ? t('Notifications, new messages') : t('Notifications')
              }
            />
          }
        >
          <Bell aria-hidden='true' />
          {unread ? (
            <span
              data-slot='unread-dot'
              className='bg-destructive absolute top-1.5 right-1.5 size-2 rounded-full'
            />
          ) : null}
        </PopoverTrigger>
        <PopoverContent align='end' className='flex w-80 flex-col gap-2 p-3'>
          <div className='flex items-center justify-between'>
            <p className='text-sm font-medium'>{t('Notifications')}</p>
            {items.length > 0 ? (
              <Button variant='ghost' size='xs' onClick={clear}>
                {t('Clear')}
              </Button>
            ) : null}
          </div>
          {items.length === 0 ? (
            <p className='text-muted-foreground py-4 text-center text-sm'>
              {t('No notifications yet')}
            </p>
          ) : (
            <ul className='flex max-h-72 flex-col gap-1 overflow-y-auto'>
              {items.map((item) => (
                <li key={item.id}>
                  <button
                    type='button'
                    disabled={!item.taskId}
                    className='hover:bg-muted flex w-full items-start gap-2 rounded-md p-2 text-start disabled:hover:bg-transparent'
                    onClick={() => {
                      setOpen(false)
                      markAllRead()
                      setTaskPanelOpen(true)
                    }}
                  >
                    <span
                      className={
                        item.read
                          ? 'mt-1.5 size-2 shrink-0'
                          : 'bg-destructive mt-1.5 size-2 shrink-0 rounded-full'
                      }
                    />
                    <span className='min-w-0 flex-1'>
                      <span className='block text-sm'>
                        {t(item.title, item.params ?? {})}
                      </span>
                      <span className='text-muted-foreground text-xs'>
                        {formatTimestampRelative(
                          item.createdAt,
                          'milliseconds',
                          locale
                        )}
                      </span>
                    </span>
                  </button>
                </li>
              ))}
            </ul>
          )}
          <Button
            variant='outline'
            size='sm'
            onClick={() => {
              setOpen(false)
              system.setPopoverOpen(true)
            }}
          >
            {t('System Announcements')}
            {system.unreadCount > 0 ? ` (${system.unreadCount})` : null}
          </Button>
        </PopoverContent>
      </Popover>
      {/* The shared announcement dialog; its own trigger is replaced by the bell above. */}
      <NotificationPopover
        className='hidden'
        open={system.popoverOpen}
        onOpenChange={system.setPopoverOpen}
        unreadCount={0}
        activeTab={system.activeTab}
        onTabChange={system.setActiveTab}
        notice={system.notice}
        announcements={system.announcements}
        loading={system.loading}
      />
    </>
  )
}
