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

import { FormField } from '@/components/ui/form'

import { FIELD_DESCRIPTIONS, FIELD_PLACEHOLDERS } from '../../../constants'
import { useChannelEditorContext } from '../channel-editor-context'
import { ChannelSwitchRow, ChannelTextField } from './channel-form-fields'

export function ChannelTestingFields() {
  const { t } = useTranslation()
  const { form } = useChannelEditorContext()

  return (
    <>
      <ChannelTextField
        name='test_model'
        label={t('Test Model')}
        placeholder={t(FIELD_PLACEHOLDERS.TEST_MODEL)}
        description={t(FIELD_DESCRIPTIONS.TEST_MODEL)}
      />
      <FormField
        control={form.control}
        name='auto_ban'
        render={({ field }) => (
          <ChannelSwitchRow
            label={t('Auto Ban')}
            description={t(FIELD_DESCRIPTIONS.AUTO_BAN)}
            checked={field.value === 1}
            onCheckedChange={(checked) => field.onChange(checked ? 1 : 0)}
          />
        )}
      />
    </>
  )
}
