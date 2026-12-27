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

import { JsonCodeEditor } from '@/components/json-code-editor'
import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'

import { useChannelEditorContext } from '../channel-editor-context'

const SAMPLE_HEADERS = JSON.stringify(
  {
    're:^X-Trace-.*$': true,
    'X-Foo': '{client_header:X-Foo}',
    Authorization: 'Bearer {api_key}',
  },
  null,
  2
)

export function ChannelHeaderOverrideField() {
  const { t } = useTranslation()
  const { form, sensitiveLocked, isSubmitting } = useChannelEditorContext()

  return (
    <FormField
      control={form.control}
      name='header_override'
      render={({ field }) => (
        <FormItem className='gap-3 border-t pt-4'>
          <div className='flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between'>
            <div className='space-y-1'>
              <FormLabel>{t('Request Header Override')}</FormLabel>
              <FormDescription>{t('Override request headers')}</FormDescription>
            </div>
            <div className='flex flex-wrap gap-2'>
              <Button
                type='button'
                variant='outline'
                size='sm'
                onClick={() => field.onChange(SAMPLE_HEADERS)}
              >
                {t('Fill Template')}
              </Button>
              <Button
                type='button'
                variant='ghost'
                size='sm'
                onClick={() => field.onChange('')}
              >
                {t('Clear')}
              </Button>
            </div>
          </div>
          <FormControl>
            <JsonCodeEditor
              value={field.value || ''}
              onChange={field.onChange}
              name={field.name}
              onBlur={field.onBlur}
              textareaRef={field.ref}
              disabled={sensitiveLocked || isSubmitting}
              placeholder={t('Enter JSON to override request headers')}
              heightClassName='h-40 min-h-40 max-h-40'
            />
          </FormControl>
          <FormDescription className='text-xs'>
            {t('Supported variables')}:{' '}
            <code className='bg-muted rounded px-1 py-0.5'>{'{api_key}'}</code>{' '}
            — {t('Channel key')},{' '}
            <code className='bg-muted rounded px-1 py-0.5'>
              {'{client_header:NAME}'}
            </code>{' '}
            — {t('Client header value')}
          </FormDescription>
          <FormMessage />
        </FormItem>
      )}
    />
  )
}
