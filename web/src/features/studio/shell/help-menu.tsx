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
import { useNavigate, useRouterState } from '@tanstack/react-router'
import { CircleHelp } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'

import { STUDIO_GUIDES, STUDIO_MAIN_SITE, STUDIO_RELEASES } from '../constants'
import { useStudioShellStore } from '../stores/shell-store'
import { studioSectionFromPath } from './nav-items'

type HelpMenuProps = {
  /** `rail`: icon with a label under it. `icon`: header icon button. */
  variant: 'rail' | 'icon'
}

/** "教程与帮助": fixed at the bottom left on desktop, in the header on mobile. */
export function HelpMenu(props: HelpMenuProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [releasesOpen, setReleasesOpen] = useState(false)
  const section = useRouterState({
    select: (state) => studioSectionFromPath(state.location.pathname),
  })
  const setTourStep = useStudioShellStore((state) => state.setTourStep)
  const setGuideOpen = useStudioShellStore((state) => state.setGuideOpen)
  const hasGuide = Boolean(STUDIO_GUIDES[section])

  return (
    <>
      <DropdownMenu modal={false}>
        <DropdownMenuTrigger
          render={
            props.variant === 'rail' ? (
              <button
                type='button'
                className='text-muted-foreground hover:bg-muted hover:text-foreground flex w-14 flex-col items-center gap-1 rounded-lg py-2 text-xs outline-none focus-visible:ring-2'
              />
            ) : (
              <Button
                type='button'
                variant='ghost'
                size='icon'
                aria-label={t('Tutorials and help')}
              />
            )
          }
        >
          <CircleHelp className='size-5' aria-hidden='true' />
          {props.variant === 'rail' ? t('Help') : null}
        </DropdownMenuTrigger>
        <DropdownMenuContent
          side={props.variant === 'rail' ? 'right' : 'bottom'}
          align='end'
          className='w-48'
        >
          <DropdownMenuItem onClick={() => setTourStep(0)}>
            {t('Guided tour')}
          </DropdownMenuItem>
          <DropdownMenuItem
            disabled={!hasGuide}
            onClick={() => setGuideOpen(true)}
          >
            {t('About this page')}
          </DropdownMenuItem>
          <DropdownMenuItem
            onClick={() => void navigate({ to: STUDIO_MAIN_SITE.help })}
          >
            {t('Video tutorials')}
          </DropdownMenuItem>
          <DropdownMenuItem
            onClick={() => void navigate({ to: STUDIO_MAIN_SITE.help })}
          >
            {t('Common questions')}
          </DropdownMenuItem>
          <DropdownMenuItem
            onClick={() => void navigate({ to: STUDIO_MAIN_SITE.support })}
          >
            {t('Contact support')}
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem onClick={() => setReleasesOpen(true)}>
            {t('Release notes')}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      <Dialog
        open={releasesOpen}
        onOpenChange={setReleasesOpen}
        title={t('Release notes')}
        contentClassName='sm:max-w-lg'
      >
        <ul className='flex flex-col gap-3'>
          {STUDIO_RELEASES.map((release) => (
            <li key={release.id} className='text-sm'>
              <p className='text-muted-foreground text-xs'>{release.date}</p>
              <p>{t(release.title)}</p>
            </li>
          ))}
        </ul>
      </Dialog>
    </>
  )
}
