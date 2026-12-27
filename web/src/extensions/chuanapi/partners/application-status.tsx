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

import { StatusBadge } from '@/components/status-badge'

import { applicationStatusTitle } from './catalog'
import type { PartnerApplicationStatus } from './types'

const statusVariants = {
  submitted: 'warning',
  reviewing: 'info',
  approved: 'success',
  rejected: 'danger',
  cancelled: 'neutral',
} as const

export function ApplicationStatus(props: { status: PartnerApplicationStatus }) {
  const { t } = useTranslation()
  return (
    <StatusBadge
      label={applicationStatusTitle(props.status, t)}
      variant={statusVariants[props.status]}
      copyable={false}
    />
  )
}
