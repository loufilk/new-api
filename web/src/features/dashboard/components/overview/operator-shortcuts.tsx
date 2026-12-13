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
import {
  CreditCard,
  FileText,
  Layers,
  RadioTower,
  Tags,
  Users,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { buttonVariants } from '@/components/ui/button'
import { hasPermission } from '@/lib/admin-permissions'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

export function OperatorShortcuts() {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  if (!user || user.role < ROLE.ADMIN) return null
  const item = buttonVariants({
    variant: 'outline',
    size: 'sm',
    className: 'h-auto min-h-9 justify-start gap-2 whitespace-normal',
  })
  return (
    <nav
      aria-label={t('Quick actions')}
      className='grid min-w-0 grid-cols-2 gap-2 sm:flex sm:flex-wrap'
    >
      <Link
        className={item}
        to='/usage-logs/$section'
        params={{ section: 'common' }}
      >
        <FileText aria-hidden='true' />
        {t('Usage Logs')}
      </Link>
      {hasPermission(user, 'channel', 'read') && (
        <Link className={item} to='/channels'>
          <RadioTower aria-hidden='true' />
          {t('Channels')}
        </Link>
      )}
      <Link className={item} to='/users'>
        <Users aria-hidden='true' />
        {t('Users')}
      </Link>
      {user.role === ROLE.SUPER_ADMIN && (
        <>
          <Link
            className={item}
            to='/system-settings/billing/$section'
            params={{ section: 'model-pricing' }}
          >
            <Tags aria-hidden='true' />
            {t('Model Pricing')}
          </Link>
          <Link
            className={item}
            to='/system-settings/billing/$section'
            params={{ section: 'group-pricing' }}
          >
            <Layers aria-hidden='true' />
            {t('Group Pricing')}
          </Link>
          <Link
            className={item}
            to='/system-settings/billing/$section'
            params={{ section: 'payment' }}
          >
            <CreditCard aria-hidden='true' />
            {t('Payment Gateway')}
          </Link>
        </>
      )}
    </nav>
  )
}
