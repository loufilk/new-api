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
import { Megaphone, X } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { STUDIO_RELEASES } from '../../constants'
import { useStudioPreferencesStore } from '../../stores/preferences-store'

/** "上新提示": the latest release note, until the user closes it. */
export function HomeAnnouncement() {
  const { t } = useTranslation()
  const dismissed = useStudioPreferencesStore(
    (state) => state.dismissedAnnouncements
  )
  const dismiss = useStudioPreferencesStore(
    (state) => state.dismissAnnouncement
  )
  const release = STUDIO_RELEASES.at(0)
  if (!release || dismissed.includes(release.id)) return null

  return (
    <aside
      aria-label={t('Announcement')}
      className='bg-muted/50 flex min-w-0 items-start gap-2 rounded-lg border p-3'
    >
      <Megaphone
        aria-hidden='true'
        className='text-muted-foreground mt-0.5 size-4 shrink-0'
      />
      <p className='min-w-0 flex-1 text-sm break-words'>{t(release.title)}</p>
      <Button
        type='button'
        variant='ghost'
        size='icon-xs'
        aria-label={t('Dismiss')}
        onClick={() => dismiss(release.id)}
      >
        <X aria-hidden='true' />
      </Button>
    </aside>
  )
}
