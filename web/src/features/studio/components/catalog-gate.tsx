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
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'

import { useStudioCatalog } from '../hooks/use-studio-catalog'

type StudioCatalogGateProps = {
  /** Shorter loading and error states, for a side panel. */
  compact?: boolean
  children: ReactNode
}

/** Shows its children once the account's models are loaded. */
export function StudioCatalogGate(props: StudioCatalogGateProps) {
  const { t } = useTranslation()
  const catalog = useStudioCatalog()

  if (catalog.isLoading) {
    return <LoadingState className={props.compact ? 'min-h-32' : undefined} />
  }
  if (catalog.isError) {
    return (
      <ErrorState
        className={props.compact ? 'min-h-40' : undefined}
        title={t('Could not load your models')}
        onRetry={() => void catalog.refetch()}
      />
    )
  }
  return props.children
}
