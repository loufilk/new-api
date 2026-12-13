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
import { defaultStringifySearch } from '@tanstack/react-router'
import { ExternalLink } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { buttonVariants } from '@/components/ui/button'
import { hasPermission } from '@/lib/admin-permissions'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

// Keep the request and its filters open. Only send the numeric lookup key
// to the destination, never the log, credential, or source query string.
export function LogRelatedLinks(props: { userId: number; channelId: number }) {
  const { t } = useTranslation()
  const viewer = useAuthStore((state) => state.auth.user)
  if (!viewer || viewer.role < ROLE.ADMIN) return null

  const targets = [
    { path: '/users', label: t('User'), id: props.userId },
    ...(hasPermission(viewer, 'channel', 'read')
      ? [{ path: '/channels', label: t('Channel'), id: props.channelId }]
      : []),
  ].filter(({ id }) => Number.isSafeInteger(id) && id > 0)
  if (!targets.length) return null

  return (
    <div className='flex flex-wrap gap-2'>
      {targets.map(({ path, label, id }) => (
        <a
          key={path}
          className={buttonVariants({ variant: 'outline', size: 'sm' })}
          href={path + defaultStringifySearch({ filter: String(id) })}
          target='_blank'
          rel='noopener noreferrer'
        >
          {label} #{id}
          <ExternalLink aria-hidden='true' />
          <span className='sr-only'> {t('Open in new tab')}</span>
        </a>
      ))}
    </div>
  )
}
