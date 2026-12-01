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
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Separator } from '@/components/ui/separator'
import { extensionBrandLogo } from '@/extensions'
import { formatQuota } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import { STUDIO_MAIN_SITE } from '../constants'
import { StudioAccountMenu } from './account-menu'
import { HelpMenu } from './help-menu'
import { StudioNotifications } from './notifications'
import { TaskPanel } from './task-panel'

/** Top bar. Right side order is fixed: enterprise, tasks, balance | top up, notifications, avatar. */
export function StudioHeader() {
  const { t } = useTranslation()
  const quota = useAuthStore((state) => state.auth.user?.quota ?? 0)

  return (
    <header className='bg-background flex h-12 shrink-0 items-center gap-1 border-b px-2 sm:gap-2 sm:px-3'>
      <Link
        to='/studio'
        className='hover:bg-muted flex min-w-0 items-center gap-2 rounded-md px-1.5 py-1 text-sm font-semibold outline-none focus-visible:ring-2'
      >
        <img src={extensionBrandLogo()} alt='' className='size-6 rounded-md' />
        <span className='truncate'>{t('Wanchuan Studio')}</span>
      </Link>
      <div className='ms-auto flex shrink-0 items-center gap-0.5 sm:gap-1.5'>
        <Button
          variant='ghost'
          size='sm'
          className='text-muted-foreground hidden font-normal lg:inline-flex'
          render={<Link to={STUDIO_MAIN_SITE.enterprise} />}
        >
          {t('Enterprise')}
        </Button>
        <TaskPanel />
        <div
          data-tour='balance'
          className='flex items-center gap-1.5 rounded-md border px-2 py-1 text-sm'
        >
          <span className='tabular-nums' aria-label={t('Balance')}>
            {formatQuota(quota)}
          </span>
          <Separator orientation='vertical' className='h-4' />
          <Link
            to={STUDIO_MAIN_SITE.wallet}
            className='text-primary font-medium hover:underline'
          >
            {t('Top up')}
          </Link>
        </div>
        <StudioNotifications />
        <span className='md:hidden'>
          <HelpMenu variant='icon' />
        </span>
        <StudioAccountMenu />
      </div>
    </header>
  )
}
