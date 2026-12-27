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

import { FIELD_DESCRIPTIONS, FIELD_PLACEHOLDERS } from '../../../constants'
import { useChannelEditorContext } from '../channel-editor-context'
import { ChannelTextField } from './channel-form-fields'

export function ChannelNotesFields() {
  const { t } = useTranslation()

  return (
    <>
      <ChannelTextField
        name='tag'
        label={t('Tag')}
        placeholder={t(FIELD_PLACEHOLDERS.TAG)}
        description={t(FIELD_DESCRIPTIONS.TAG)}
      />
      <ChannelTextField
        name='remark'
        rows={2}
        label={t('Remark')}
        placeholder={t(FIELD_PLACEHOLDERS.REMARK)}
        description={t(FIELD_DESCRIPTIONS.REMARK)}
      />
      <ChannelOwnerLabelField />
    </>
  )
}

function ChannelOwnerLabelField() {
  const { t } = useTranslation()
  const { form, values, sensitiveLocked } = useChannelEditorContext()

  return (
    <FormField
      control={form.control}
      name='model_owned_by'
      render={({ field }) => (
        <FormItem>
          <FormLabel>{t('Channel model owner label')}</FormLabel>
          <FormControl>
            <Input
              {...field}
              value={field.value ?? ''}
              disabled={sensitiveLocked}
            />
          </FormControl>
          <FormDescription>
            {t(
              'Stored as channel metadata. Public model lists and details use the site-wide owner setting. This label does not select a routing channel.'
            )}
          </FormDescription>
          <Button
            type='button'
            variant='outline'
            size='sm'
            className='w-fit'
            disabled={sensitiveLocked || !values.name.trim()}
            onClick={() =>
              form.setValue('model_owned_by', form.getValues('name'), {
                shouldDirty: true,
                shouldValidate: true,
              })
            }
          >
            {t('Use channel name as label')}
          </Button>
          <FormMessage />
        </FormItem>
      )}
    />
  )
}
