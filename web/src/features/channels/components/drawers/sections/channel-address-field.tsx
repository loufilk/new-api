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
import { AlertCircle } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'

import {
  CHANNEL_TYPE_SGLANG,
  CHANNEL_TYPE_TASK_PLUGIN,
  CHANNEL_TYPE_VLLM,
  FIELD_PLACEHOLDERS,
} from '../../../constants'
import { getChannelTypeConfig } from '../../../lib/channel-type-config'
import { assessBaseUrlTrust } from '../../../lib/task-plugin-base-url'
import { useChannelEditorContext } from '../channel-editor-context'
import { ChannelSelectField, ChannelTextField } from './channel-form-fields'

const SELF_HOSTED_TYPES = new Set([CHANNEL_TYPE_VLLM, CHANNEL_TYPE_SGLANG])
const VOLCENGINE_CODING_PLAN = 'doubao-coding-plan'
const VOLCENGINE_ENDPOINTS = [
  'https://ark.cn-beijing.volces.com',
  'https://ark.ap-southeast.bytepluses.com',
]

/** The upstream address, for providers that do not ask for it themselves. */
export function ChannelAddressField() {
  const { t } = useTranslation()
  const { values, queries } = useChannelEditorContext()
  const type = values.type
  let placeholder =
    queries.defaultBaseURLs?.[type] || t(FIELD_PLACEHOLDERS.BASE_URL)
  if (SELF_HOSTED_TYPES.has(type)) {
    placeholder = t(
      getChannelTypeConfig(type).hints?.baseUrl || FIELD_PLACEHOLDERS.BASE_URL
    )
  }

  if ([3, 8, 36].includes(type)) return null
  if (type === CHANNEL_TYPE_TASK_PLUGIN) {
    return <PluginAddressField placeholder={placeholder} />
  }
  if (type === 45) return <VolcEngineAddressField placeholder={placeholder} />
  if (type === 22) {
    return (
      <ChannelTextField
        name='base_url'
        label={t('Private Deployment URL')}
        placeholder={placeholder}
        description={t(
          'For private deployments, format: https://fastgpt.run/api/openapi'
        )}
      />
    )
  }
  return (
    <ChannelTextField
      name='base_url'
      required={SELF_HOSTED_TYPES.has(type)}
      label={t('Base URL')}
      placeholder={placeholder}
      description={t(
        'Custom API base URL. For official channels, New API has built-in addresses. Only fill this for third-party proxy sites or special endpoints. Do not add /v1 or trailing slash.'
      )}
    />
  )
}

function VolcEngineAddressField(props: { placeholder: string }) {
  const { t } = useTranslation()
  const { values, sensitiveLocked, volcEngineUnlock } =
    useChannelEditorContext()

  if (volcEngineUnlock.unlocked) {
    return (
      <ChannelTextField
        name='base_url'
        required
        label={t('API Base URL')}
        placeholder={props.placeholder}
        description={t('Enter custom API endpoint URL')}
      />
    )
  }
  return (
    <ChannelSelectField
      name='base_url'
      required
      label={t('API Base URL')}
      onLabelClick={volcEngineUnlock.handleClick}
      description={t('Select the API endpoint region')}
      disabled={sensitiveLocked}
      fallback={VOLCENGINE_ENDPOINTS[0]}
      options={[
        // The legacy plan stays selectable only while a channel uses it.
        ...(values.base_url === VOLCENGINE_CODING_PLAN
          ? [{ value: VOLCENGINE_CODING_PLAN, label: 'Doubao Coding Plan' }]
          : []),
        ...VOLCENGINE_ENDPOINTS.map((value) => ({ value, label: value })),
      ]}
    />
  )
}

function PluginAddressField(props: { placeholder: string }) {
  const { t } = useTranslation()
  const { form, values, plugin } = useChannelEditorContext()
  const defaultUrl = plugin.bound?.baseUrl
  // The plugin author proposes the destination host once a default is
  // prefilled, so the admin is told when the key would travel over plain HTTP
  // or to a private network before the channel is saved.
  const trust = assessBaseUrlTrust(values.base_url)

  return (
    <FormField
      control={form.control}
      name='base_url'
      render={({ field }) => (
        <FormItem>
          <FormLabel required>{t('Base URL')}</FormLabel>
          <FormControl>
            <Input placeholder={props.placeholder} {...field} />
          </FormControl>
          {defaultUrl ? (
            <FormDescription className='flex flex-wrap items-center gap-x-1'>
              <span>{t('Plugin default')}:</span>
              <span className='font-mono break-all'>{defaultUrl}</span>
              {(field.value ?? '').trim().replace(/\/+$/, '') !==
                defaultUrl && (
                <Button
                  type='button'
                  variant='link'
                  size='xs'
                  className='h-auto p-0'
                  onClick={() =>
                    form.setValue('base_url', defaultUrl, {
                      shouldDirty: true,
                      shouldValidate: true,
                    })
                  }
                >
                  {t('Use default')}
                </Button>
              )}
            </FormDescription>
          ) : (
            <FormDescription>
              {t(
                'Required. The upstream address this plugin sends requests to.'
              )}
            </FormDescription>
          )}
          <FormMessage />
          {(trust?.plainHttp || trust?.privateHost) && (
            <Alert>
              <AlertCircle />
              <AlertDescription>
                {trust.plainHttp &&
                  t(
                    'This base URL uses plain HTTP, so the channel key is sent unencrypted.'
                  )}
                {trust.plainHttp && trust.privateHost && ' '}
                {trust.privateHost &&
                  t(
                    'This base URL points at a private or local network host. Make sure it is an upstream you control.'
                  )}
              </AlertDescription>
            </Alert>
          )}
        </FormItem>
      )}
    />
  )
}
