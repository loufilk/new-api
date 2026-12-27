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
import { ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import type { FailureLink, FailureReason } from '../lib/failure-reason'

const LINKS: Record<
  FailureLink,
  { to: '/channel-status' | '/keys' | '/pricing' | '/wallet'; label: string }
> = {
  groups: { to: '/channel-status', label: 'See which groups work' },
  keys: { to: '/keys', label: 'Manage keys' },
  models: { to: '/pricing', label: 'See models by group' },
  wallet: { to: '/wallet', label: 'Top up' },
}

export function FailureNotice(props: { reason: FailureReason }) {
  const { t } = useTranslation()
  const link = props.reason.link ? LINKS[props.reason.link] : undefined
  return (
    <section
      aria-label={t('Why it failed')}
      className='bg-destructive/8 space-y-1.5 rounded-2xl p-4'
    >
      <h3 className='text-base font-semibold'>{t(props.reason.title)}</h3>
      <p className='text-sm leading-6'>{t(props.reason.advice)}</p>
      {link && (
        <Link
          to={link.to}
          className='text-primary inline-flex items-center gap-0.5 text-sm font-medium hover:underline'
        >
          {t(link.label)}
          <ChevronRight aria-hidden className='size-4' />
        </Link>
      )}
    </section>
  )
}
