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

import { GroupsSettings } from '.'
import { SettingsArea } from '../components/settings-area'
import { SettingsPageFrame } from '../components/settings-page'

const defaultGroupRules = {
  GroupGroupRatio: '',
  AutoGroups: '',
  MaxTokenAutoGroups: 5,
  'group_ratio_setting.group_special_usable_group': '{}',
}

export function GroupsPage() {
  const { t } = useTranslation()
  return (
    <SettingsPageFrame title={t('Groups')}>
      <SettingsArea defaultSettings={defaultGroupRules}>
        {(settings) => (
          <GroupsSettings
            rules={{
              ...settings,
              MaxTokenAutoGroups: String(settings.MaxTokenAutoGroups),
            }}
          />
        )}
      </SettingsArea>
    </SettingsPageFrame>
  )
}
