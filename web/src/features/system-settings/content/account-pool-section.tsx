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
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { extensionConsoleTools } from '@/extensions'
import { ROLE } from '@/lib/roles'
import { statusQueryOptions } from '@/lib/status-query'
import { useAuthStore } from '@/stores/auth-store'

import { SettingsSwitchField } from '../components/settings-form-layout'
import { SettingsSaveEntry } from '../components/settings-save'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

export function AccountPoolSection() {
  const { t } = useTranslation()
  const isRoot = useAuthStore(
    (state) => state.auth.user?.role === ROLE.SUPER_ADMIN
  )
  // The periodic options map can lag on another node. Read the authoritative
  // bool from status before presenting an editable value, with no cache fallback.
  const query = useQuery({
    ...statusQueryOptions,
    enabled: isRoot,
    staleTime: 0,
    placeholderData: undefined,
    refetchOnMount: 'always',
    retry: false,
    meta: { errorToast: false },
  })
  const savedEnabled = query.data?.account_pool_enabled === true
  const [draft, setDraft] = useState<boolean | null>(null)
  const enabled = draft ?? savedEnabled
  const updateOption = useUpdateOption()
  if (!isRoot) return null
  if (query.isError) {
    return (
      <ErrorState
        title={t('Failed to load settings')}
        onRetry={() => void query.refetch()}
      />
    )
  }
  if (!query.isFetchedAfterMount) return <LoadingState />
  const PoolDiagnostics = extensionConsoleTools().accountPoolDiagnostics

  return (
    <SettingsSection title={t('pool.title')}>
      <SettingsSwitchField
        controlId='account-pool-enabled'
        label={t('Enable account pool page')}
        description={t(
          'Disabled by default. Turning this off hides the entry and blocks the account pool page and API. Sub2API forwarding, model tests and referral rewards are unaffected.'
        )}
        checked={enabled}
        onCheckedChange={(next) =>
          setDraft(next === savedEnabled ? null : next)
        }
        disabled={updateOption.isPending}
      />
      <p className='text-muted-foreground text-sm'>
        {t(
          'Saved changes take effect without a restart. Enabling the page does not configure a Sub2API connection or change stored connection settings.'
        )}
      </p>
      <SettingsSaveEntry
        changes={enabled === savedEnabled ? 0 : 1}
        onSave={async () => {
          await updateOption.mutateAsync({
            key: 'AccountPoolEnabled',
            value: enabled,
          })
          setDraft(null)
        }}
        onDiscard={() => setDraft(null)}
      />
      <PoolDiagnostics />
    </SettingsSection>
  )
}
