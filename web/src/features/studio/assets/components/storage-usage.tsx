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
import { useEffect } from 'react'
import { useTranslation } from 'react-i18next'

import { Progress } from '@/components/ui/progress'
import { toIntlLocale } from '@/i18n/languages'
import { formatBytes } from '@/lib/format'

import {
  refreshStudioStorageUsage,
  useStudioStorageStore,
} from '../../storage/studio-db'

/** How much of the account's cloud storage is used. Hidden with local storage. */
export function StorageUsage() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const remote = useStudioStorageStore((state) => state.mode === 'remote')
  const usage = useStudioStorageStore((state) => state.usage)

  // Another device may have added or removed assets since the last visit.
  useEffect(() => {
    if (remote) void refreshStudioStorageUsage()
  }, [remote])

  if (!remote || !usage) return null
  const percent =
    usage.limit > 0 ? Math.min(100, (usage.bytes / usage.limit) * 100) : 0

  return (
    <div
      className='flex w-40 flex-col gap-1'
      data-testid='studio-storage-usage'
    >
      <span className='text-muted-foreground text-xs tabular-nums'>
        {t('{{used}} of {{limit}} used', {
          used: formatBytes(usage.bytes, locale),
          limit: formatBytes(usage.limit, locale),
        })}
      </span>
      <Progress value={percent} aria-label={t('Cloud storage used')} />
    </div>
  )
}
