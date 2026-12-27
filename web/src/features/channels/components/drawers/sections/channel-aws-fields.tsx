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

import { useChannelEditorContext } from '../channel-editor-context'
import { ChannelSelectField } from './channel-form-fields'

export function ChannelAwsFields() {
  const { t } = useTranslation()
  const { values, sensitiveLocked } = useChannelEditorContext()

  return (
    <>
      <ChannelSelectField
        name='aws_api_type'
        label={t('AWS API')}
        description={t(
          'Use Mantle for supported Claude models and automatic prompt caching. Keep InvokeModel for older models and Amazon Nova.'
        )}
        disabled={sensitiveLocked}
        fallback='invoke_model'
        options={[
          { value: 'invoke_model', label: t('InvokeModel (legacy)') },
          { value: 'mantle', label: t('Mantle (Messages API)') },
        ]}
      />
      <ChannelSelectField
        name='aws_key_type'
        label={t('AWS Key Format')}
        description={
          values.aws_key_type === 'api_key'
            ? t('API Key mode: use APIKey|Region')
            : t('AK/SK mode: use AccessKey|SecretAccessKey|Region')
        }
        disabled={sensitiveLocked}
        options={[
          { value: 'ak_sk', label: t('AccessKey / SecretAccessKey') },
          { value: 'api_key', label: t('API Key') },
        ]}
      />
    </>
  )
}
