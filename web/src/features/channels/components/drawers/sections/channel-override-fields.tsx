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

import { JsonEditor } from '@/components/json-editor'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'

import { useChannelEditorContext } from '../channel-editor-context'
import { ChannelRequestPluginsField } from '../channel-request-plugins-field'
import { ChannelHeaderOverrideField } from './channel-header-override-field'
import { ChannelParamOverrideField } from './channel-param-override-field'

/** Rules that rewrite this channel's requests, headers and status codes. */
export function ChannelOverrideFields() {
  const { t } = useTranslation()
  const { form, canBindTaskPlugin, sensitiveLocked, isSubmitting } =
    useChannelEditorContext()

  return (
    <>
      <FormField
        control={form.control}
        name='status_code_mapping'
        render={({ field }) => (
          <FormItem className='gap-3'>
            <div className='space-y-1'>
              <FormLabel>{t('Status Code Mapping')}</FormLabel>
              <FormDescription>
                {t('Map upstream status codes to different codes')}
              </FormDescription>
            </div>
            <FormControl>
              <JsonEditor
                value={field.value || ''}
                onChange={field.onChange}
                disabled={isSubmitting}
                keyPlaceholder='400'
                valuePlaceholder='500'
                keyLabel={t('Original Code')}
                valueLabel={t('Mapped Code')}
                emptyMessage={t('No status code mappings configured.')}
                template={{ '400': '500', '429': '503' }}
                valueType='string'
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      {sensitiveLocked && (
        <p className='text-muted-foreground text-xs'>
          {t('No permission to perform this action')}
        </p>
      )}
      <fieldset
        disabled={sensitiveLocked}
        className='min-w-0 space-y-4 disabled:opacity-60'
      >
        <ChannelParamOverrideField />
        {canBindTaskPlugin && (
          <FormField
            control={form.control}
            name='request_plugins'
            render={({ field }) => (
              <FormItem className='gap-3 border-t pt-4'>
                <div className='space-y-1'>
                  <FormLabel>{t('Request processing plugins')}</FormLabel>
                  <FormDescription>
                    {t(
                      "Instances for all requests or for this channel's groups also apply."
                    )}
                  </FormDescription>
                </div>
                <FormControl>
                  <ChannelRequestPluginsField
                    value={field.value ?? []}
                    onChange={field.onChange}
                    disabled={sensitiveLocked || isSubmitting}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
        )}
        <ChannelHeaderOverrideField />
      </fieldset>
    </>
  )
}
