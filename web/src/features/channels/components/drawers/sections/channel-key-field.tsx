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
import type { TFunction } from 'i18next'
import { Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Textarea } from '@/components/ui/textarea'

import { FIELD_DESCRIPTIONS } from '../../../constants'
import {
  deduplicateKeys,
  getKeyPromptForType,
  type ChannelFormValues,
} from '../../../lib'
import { useChannelEditorContext } from '../channel-editor-context'
import { ChannelSavedKey } from './channel-saved-key'

function getKeyPlaceholder(
  t: TFunction,
  values: ChannelFormValues,
  options: { isEditing: boolean; batch: boolean; pluginHint: string }
): string {
  if (options.isEditing) return t('Leave empty to keep existing key')
  if (options.pluginHint) {
    return options.batch
      ? t('Enter one key per line, format: {{format}}', {
          format: options.pluginHint,
        })
      : options.pluginHint
  }
  if (values.type === 33 && values.aws_key_type === 'api_key') {
    return options.batch
      ? t('Enter API Key, one per line, format: APIKey|Region')
      : t('Enter API Key, format: APIKey|Region')
  }
  if (values.type === 33) {
    return options.batch
      ? t('Enter key, one per line, format: AccessKey|SecretAccessKey|Region')
      : t('Enter key, format: AccessKey|SecretAccessKey|Region')
  }
  if (options.batch) return t('Enter one key per line for batch creation')
  return t(getKeyPromptForType(values.type))
}

export function ChannelKeyField() {
  const { t } = useTranslation()
  const {
    form,
    values,
    plugin,
    isEditing,
    isBatchMode,
    isMultiKeyChannel,
    canRevealChannelKey,
  } = useChannelEditorContext()
  const pluginHint = plugin.keyHint || ''
  let description = t(FIELD_DESCRIPTIONS.KEY)
  if (isBatchMode) {
    description = t('Enter one API key per line for batch creation')
  }
  if (isEditing) {
    description = t(
      'Enter new key to update, or leave empty to keep current key'
    )
  }

  const removeDuplicates = () => {
    const key = form.getValues('key')
    if (!key?.trim()) {
      toast.info(t('Please enter keys first'))
      return
    }
    const result = deduplicateKeys(key)
    if (result.removedCount === 0) {
      toast.info(t('No duplicate keys found'))
      return
    }
    form.setValue('key', result.deduplicatedText)
    toast.success(
      t(
        'Removed {{removed}} duplicate key(s). Before: {{before}}, After: {{after}}',
        {
          removed: result.removedCount,
          before: result.beforeCount,
          after: result.afterCount,
        }
      )
    )
  }

  return (
    <FormField
      control={form.control}
      name='key'
      render={({ field }) => (
        <FormItem>
          <FormLabel required>{t('API Key')}</FormLabel>
          <FormControl>
            <Textarea
              placeholder={getKeyPlaceholder(t, values, {
                isEditing,
                batch: isBatchMode,
                pluginHint,
              })}
              rows={isBatchMode ? 8 : 3}
              {...field}
            />
          </FormControl>
          <FormDescription>
            <span className='flex flex-col gap-2'>
              <span>{description}</span>
              {isMultiKeyChannel && (
                <span className='text-warning'>
                  {values.key_mode === 'replace'
                    ? t(
                        'Replace mode: Will completely replace all existing keys'
                      )
                    : t(
                        'Append mode: New keys will be added to the end of the existing key list'
                      )}
                </span>
              )}
              {pluginHint && (
                <span>
                  {t('Key format')}:{' '}
                  <span className='font-mono break-all'>{pluginHint}</span>
                </span>
              )}
              {!isEditing && isBatchMode && (
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  onClick={removeDuplicates}
                  className='w-fit'
                >
                  <Trash2 aria-hidden='true' />
                  {t('Remove Duplicates')}
                </Button>
              )}
            </span>
          </FormDescription>
          {isEditing && canRevealChannelKey && <ChannelSavedKey />}
          <FormMessage />
        </FormItem>
      )}
    />
  )
}
