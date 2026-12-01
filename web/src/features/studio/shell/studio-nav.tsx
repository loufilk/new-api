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
import { Link, useRouterState } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'

import { HelpMenu } from './help-menu'
import { STUDIO_NAV_ITEMS, studioSectionFromPath } from './nav-items'

type StudioNavProps = {
  /** `rail` is the desktop left column, `bar` the mobile bottom bar. */
  variant: 'rail' | 'bar'
}

export function StudioNav(props: StudioNavProps) {
  const { t } = useTranslation()
  const active = useRouterState({
    select: (state) => studioSectionFromPath(state.location.pathname),
  })
  const rail = props.variant === 'rail'

  return (
    <nav
      aria-label={t('Studio navigation')}
      data-tour={rail ? 'nav' : 'nav-mobile'}
      className={cn(
        'bg-sidebar shrink-0',
        rail
          ? 'hidden w-[4.5rem] flex-col items-center gap-1 border-e py-2 md:flex'
          : 'flex items-stretch border-t md:hidden'
      )}
    >
      <ul
        className={cn(
          'flex gap-1',
          rail ? 'flex-col' : 'flex-1 justify-around'
        )}
      >
        {STUDIO_NAV_ITEMS.map((item) => {
          const Icon = item.icon
          const current = item.section === active
          return (
            <li key={item.section}>
              <Link
                to={item.to}
                aria-current={current ? 'page' : undefined}
                data-tour={`nav-${item.section}`}
                className={cn(
                  'text-muted-foreground hover:bg-muted hover:text-foreground flex flex-col items-center gap-1 rounded-lg text-xs outline-none focus-visible:ring-2',
                  rail ? 'w-14 py-2' : 'min-w-12 px-1 py-1.5',
                  current && 'bg-muted text-foreground font-medium'
                )}
              >
                <Icon className='size-5' aria-hidden='true' />
                {t(item.label)}
              </Link>
            </li>
          )
        })}
      </ul>
      {rail ? (
        <div className='mt-auto'>
          <HelpMenu variant='rail' />
        </div>
      ) : null}
    </nav>
  )
}
