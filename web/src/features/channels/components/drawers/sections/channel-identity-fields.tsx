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

/** The name admins see and, for a new channel, whether it starts enabled. */
export function ChannelIdentityFields() {
  const { t } = useTranslation()
  const { form, values, isEditing, sensitiveLocked } = useChannelEditorContext()

  return (
    <>
      <ChannelTextField
        name='name'
        required
        label={t('Name')}
        placeholder={t(FIELD_PLACEHOLDERS.NAME)}
      />
      {!isEditing && (
        <FormField
          control={form.control}
          name='status'
          render={({ field }) => (
            <ChannelSwitchRow
              label={t('Enabled')}
              description={t('Enable or disable this channel')}
              checked={field.value === 1}
              onCheckedChange={(checked) => field.onChange(checked ? 1 : 2)}
            />
          )}
        />
      )}
      {values.type === 1 && (
        <ChannelTextField
          name='openai_organization'
          label={t('OpenAI Organization')}
          placeholder={t('org-...')}
          disabled={sensitiveLocked}
          description={
            sensitiveLocked
              ? t('No permission to perform this action')
              : t(FIELD_DESCRIPTIONS.OPENAI_ORG)
          }
        />
      )}
    </>
  )
}
