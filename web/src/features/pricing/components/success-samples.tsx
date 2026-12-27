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

import { getSuccessRateDotClass } from '@/features/performance-metrics/lib/format'
import { cn } from '@/lib/utils'

import { successSamples } from '../lib/market-measurements'
import type { ModelPerfBadgeData } from './model-perf-badge'

/** One bar per hour that had requests, oldest first. */
export function SuccessSamples(props: {
  perf: ModelPerfBadgeData | undefined
}) {
  const { t } = useTranslation()
  const samples = successSamples(props.perf)
  if (samples.length === 0) return null
  return (
    <span
      role='img'
      aria-label={t('Request success rate sampled over the last 24 hours')}
      className='flex h-2.5 items-end gap-px'
    >
      {samples.map((point) => (
        <span
          key={point.ts}
          aria-hidden
          className={cn(
            'h-full w-[3px] rounded-xs',
            getSuccessRateDotClass(point.success_rate)
          )}
        />
      ))}
    </span>
  )
}
