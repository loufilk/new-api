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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import type { PageTab } from '../components/page-tabs'

export function useLogPageTabs(): PageTab[] {
  const { t } = useTranslation()
  return useMemo(
    () => [
      { title: t('Calls'), url: '/usage-logs/common' },
      { title: t('Task Logs'), url: '/usage-logs/task' },
      { title: t('Drawing Logs'), url: '/usage-logs/drawing' },
      { title: t('Audit Logs'), url: '/usage-logs/audit' },
    ],
    [t]
  )
}

export function useAccountPageTabs(): PageTab[] {
  const { t } = useTranslation()
  return useMemo(
    () => [
      { title: t('Profile'), url: '/profile' },
      { title: t('Security & Access'), url: '/security' },
    ],
    [t]
  )
}
