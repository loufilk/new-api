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

import { Alert, AlertDescription } from '@/components/ui/alert'

import { useChannelEditorContext } from '../channel-editor-context'
import { ChannelAwsFields } from './channel-aws-fields'
import { ChannelSwitchField, ChannelTextField } from './channel-form-fields'
import { ChannelVertexFields } from './channel-vertex-fields'

/** Settings only one provider asks for, above the shared address and key. */
export function ChannelProviderFields() {
  const { t } = useTranslation()
  const { values, sensitiveLocked } = useChannelEditorContext()

  switch (values.type) {
    case 3:
      return (
        <>
          <ChannelTextField
            name='base_url'
            required
            label={t('AZURE_OPENAI_ENDPOINT')}
            placeholder={t('e.g., https://docs-test-001.openai.azure.com')}
            description={t('Your Azure OpenAI endpoint URL')}
          />
          <ChannelTextField
            name='other'
            required
            label={t('Default API Version')}
            placeholder={t('e.g., 2025-04-01-preview')}
            description={t('Default API version for this channel')}
          />
          <ChannelTextField
            name='azure_responses_version'
            label={t('Responses API Version')}
            placeholder={t('e.g., preview')}
            description={t(
              'Default Responses API version, if empty, will use the API version above'
            )}
          />
        </>
      )
    case 8:
      return (
        <ChannelTextField
          name='base_url'
          required
          label={
            <>
              {t('Full Base URL (supports')} {'{'}
              {t('model')}
              {'}'} {t('variable)')}
            </>
          }
          placeholder={t('e.g., https://api.openai.com/v1/chat/completions')}
          description={
            <>
              {t('Enter the complete URL, supports')} {'{'}
              {t('model')}
              {'}'} {t('variable')}
            </>
          }
        />
      )
    case 18:
      return (
        <ChannelTextField
          name='other'
          required
          label={t('Model Version')}
          placeholder={t('e.g., v2.1')}
          description={t(
            'Spark model version, e.g., v2.1 (version number in API URL)'
          )}
        />
      )
    case 20:
      return (
        <ChannelSwitchField
          name='is_enterprise_account'
          label={t('Enterprise Account')}
          description={t(
            'Enable if this is an OpenRouter enterprise account with special response format'
          )}
          disabled={sensitiveLocked}
        />
      )
    case 21:
      return (
        <ChannelTextField
          name='other'
          required
          label={t('Knowledge Base ID')}
          placeholder={t('e.g., 123456')}
          description={t('Enter the knowledge base ID')}
        />
      )
    case 33:
      return <ChannelAwsFields />
    case 36:
      return (
        <ChannelTextField
          name='base_url'
          required
          label={t('API Base URL (Important: Not Chat API)')}
          placeholder={t('e.g., https://api.example.com (path before /suno)')}
          description={t(
            'Enter the path before /suno, usually just the domain'
          )}
        />
      )
    case 39:
      return (
        <ChannelTextField
          name='other'
          required
          label={t('Account ID')}
          placeholder={t('e.g., d6b5da8hk1awo8nap34ube6gh')}
          description={t('Your Cloudflare Account ID')}
        />
      )
    case 40:
      return (
        <Alert>
          <AlertDescription>
            {t('Referral link:')}{' '}
            <a
              href='https://cloud.siliconflow.cn/i/hij0YNTZ'
              target='_blank'
              rel='noopener noreferrer'
              className='text-primary underline'
            >
              {t('https://cloud.siliconflow.cn/i/hij0YNTZ')}
            </a>
          </AlertDescription>
        </Alert>
      )
    case 41:
      return <ChannelVertexFields />
    case 49:
      return (
        <ChannelTextField
          name='other'
          required
          label={t('Provider agent ID')}
          placeholder={t('e.g., 7342866812345')}
          description={t('Enter the Coze agent ID')}
        />
      )
    default:
      return null
  }
}
