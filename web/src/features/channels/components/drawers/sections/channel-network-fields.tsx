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

import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import { useChannelEditorContext } from '../channel-editor-context'
import {
  ChannelSelectField,
  ChannelSwitchField,
  ChannelTextField,
} from './channel-form-fields'

const SHARD_OPTIONS = Array.from({ length: 8 }, (_, index) => {
  const value = String(index + 1)
  return { value, label: value }
})

/** How this server connects to the upstream. */
export function ChannelNetworkFields() {
  const { t } = useTranslation()
  const { form, sensitiveLocked } = useChannelEditorContext()

  return (
    <>
      <ChannelTextField
        name='proxy'
        label={t('Proxy Address')}
        placeholder={t('socks5://user:pass@host:port')}
        description={t(
          'Network proxy for this channel (supports HTTP, HTTPS, SOCKS5, and SOCKS5H)'
        )}
      />
      <ChannelSelectField
        name='http_protocol'
        label={t('HTTP Protocol')}
        description={t(
          'Auto negotiates HTTP/2 when available. HTTP/1.1 forces multiple keep-alive connections under concurrency.'
        )}
        disabled={sensitiveLocked}
        fallback='auto'
        options={[
          { value: 'auto', label: t('Auto') },
          { value: 'http1', label: t('HTTP/1.1') },
        ]}
        onChange={(protocol) => {
          if (protocol !== 'http1') return
          form.setValue('http2_connection_shards', 1, {
            shouldDirty: true,
            shouldValidate: true,
          })
        }}
      />
      <ConnectionShardsField />
      <ChannelSwitchField
        name='tls_insecure_skip_verify'
        label={t('Skip Upstream TLS Verification')}
        description={t(
          'Accept upstream certificates that fail validation, such as self-signed ones. Only enable for trusted internal upstreams.'
        )}
        disabled={sensitiveLocked}
      />
      <ChannelSwitchField
        name='disable_task_polling_sleep'
        label={t('Skip async task polling delay')}
        description={t(
          'Do not wait one second between polling async tasks for this channel'
        )}
        disabled={sensitiveLocked}
      />
    </>
  )
}

function ConnectionShardsField() {
  const { t } = useTranslation()
  const { form, values, sensitiveLocked } = useChannelEditorContext()
  const usesHttp1 = values.http_protocol === 'http1'

  return (
    <FormField
      control={form.control}
      name='http2_connection_shards'
      render={({ field }) => (
        <FormItem>
          <FormLabel>{t('HTTP/2 Connection Shards')}</FormLabel>
          <Select
            items={SHARD_OPTIONS}
            value={String(field.value || 1)}
            disabled={sensitiveLocked || usesHttp1}
            onValueChange={(value) => field.onChange(Number(value))}
          >
            <FormControl>
              <SelectTrigger disabled={sensitiveLocked || usesHttp1}>
                <SelectValue />
              </SelectTrigger>
            </FormControl>
            <SelectContent alignItemWithTrigger={false}>
              <SelectGroup>
                {SHARD_OPTIONS.map((option) => (
                  <SelectItem key={option.value} value={option.value}>
                    {option.label}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
          <FormDescription>
            {usesHttp1
              ? t(
                  'HTTP/2 connection shards are unavailable when HTTP/1.1 is selected.'
                )
              : t(
                  'Spread HTTP/2 traffic across multiple reusable connections to the same upstream origin (1-8).'
                )}
          </FormDescription>
          <FormMessage />
        </FormItem>
      )}
    />
  )
}
