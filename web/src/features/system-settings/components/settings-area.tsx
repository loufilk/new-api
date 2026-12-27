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
import { useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'

import { getOptionValue, useSystemOptions } from '../hooks/use-system-options'
import type { SystemOption } from '../types'

type SettingsAreaProps<
  TSettings extends Record<string, string | number | boolean | unknown[]>,
> = {
  defaultSettings: TSettings
  resolveSettings?: (
    settings: TSettings,
    raw: SystemOption[] | undefined
  ) => TSettings
  children: (settings: TSettings) => ReactNode
}

/** Loads the saved options a block needs before showing its form. */
export function SettingsArea<
  TSettings extends Record<string, string | number | boolean | unknown[]>,
>(props: SettingsAreaProps<TSettings>) {
  const { defaultSettings, resolveSettings } = props
  const { t } = useTranslation()
  const { data, isLoading, isError, refetch } = useSystemOptions()

  const settings = useMemo(() => {
    const saved = getOptionValue(data?.data, defaultSettings) as TSettings
    return resolveSettings ? resolveSettings(saved, data?.data) : saved
  }, [data?.data, defaultSettings, resolveSettings])

  if (isLoading) return <LoadingState message={t('Loading settings...')} />
  if (isError && !data) {
    return (
      <ErrorState
        title={t('Failed to load settings')}
        onRetry={() => void refetch()}
      />
    )
  }
  return props.children(settings)
}
