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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { useGroups } from './api'
import { GroupAccounts } from './group-accounts'
import { GroupList } from './group-list'
import { GroupRules } from './group-rules'
import type { GroupRulesOptions } from './group-rules-model'

export function GroupsSettings(props: { rules: GroupRulesOptions }) {
  const { t } = useTranslation()
  const [tab, setTab] = useState('groups')
  const groups = useGroups()

  if (groups.isPending) return <LoadingState />
  if (!groups.data) {
    return (
      <ErrorState
        description={getServerErrorMessage(groups.error)}
        onRetry={() => void groups.refetch()}
      />
    )
  }
  return (
    <Tabs value={tab} onValueChange={setTab} className='gap-4'>
      <TabsList>
        <TabsTrigger value='groups'>{t('Groups')}</TabsTrigger>
        <TabsTrigger value='accounts'>{t('Account exceptions')}</TabsTrigger>
        <TabsTrigger value='rules'>{t('Special rules')}</TabsTrigger>
      </TabsList>
      <TabsContent value='groups'>
        <GroupList
          data={groups.data}
          reload={async () => (await groups.refetch()).data}
        />
      </TabsContent>
      <TabsContent value='accounts'>
        <GroupAccounts data={groups.data} />
      </TabsContent>
      {/* Unsaved rules survive a look at the other tabs. */}
      <TabsContent value='rules' keepMounted>
        <GroupRules
          data={groups.data}
          options={props.rules}
          active={tab === 'rules'}
        />
      </TabsContent>
    </Tabs>
  )
}
