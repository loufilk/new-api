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
import type { ChangeEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'

import { useChannelEditorContext } from '../channel-editor-context'
import {
  ChannelSelectField,
  ChannelSwitchRow,
  ChannelTextField,
} from './channel-form-fields'

export function ChannelVertexFields() {
  const { t } = useTranslation()
  const { form, values, sensitiveLocked } = useChannelEditorContext()

  return (
    <>
      <ChannelSelectField
        name='vertex_key_type'
        label={t('Vertex AI Key Format')}
        description={
          values.vertex_key_type === 'json'
            ? t('JSON format supports service account JSON files')
            : t('API Key mode (does not support batch creation)')
        }
        disabled={sensitiveLocked}
        options={[
          { value: 'json', label: t('JSON') },
          { value: 'api_key', label: t('API Key') },
        ]}
      />
      <FormField
        control={form.control}
        name='vertex_api_version'
        render={({ field }) => (
          <ChannelSwitchRow
            label={t('Use Vertex AI v1beta1 endpoint')}
            description={t(
              'Switches Gemini and Imagen requests on this Vertex channel from v1 to v1beta1. Some features require v1beta1; check the Vertex AI documentation.'
            )}
            disabled={sensitiveLocked}
            checked={field.value === 'v1beta1'}
            onCheckedChange={(checked) =>
              field.onChange(checked ? 'v1beta1' : 'v1')
            }
          />
        )}
      />
      {values.vertex_key_type === 'api_key' && (
        <ChannelTextField
          name='vertex_project_id'
          label={t('Vertex AI Project ID')}
          placeholder={t('e.g., my-project-123')}
          description={t(
            'Optional. Without it, Google picks the region; with it, requests go to the deployment region below.'
          )}
        />
      )}
      {values.vertex_key_type === 'json' && <ServiceAccountFiles />}
      <ChannelTextField
        name='other'
        required
        rows={3}
        label={t('Deployment Region')}
        placeholder={t(
          'e.g., us-central1 or JSON format for model-specific regions'
        )}
        description={
          <>
            {t('Enter deployment region or JSON mapping:')} {'{'}
            {t(
              '"default": "us-central1", "claude-3-5-sonnet-20240620": "europe-west1"'
            )}
            {'}'}
          </>
        }
      />
    </>
  )
}

function ServiceAccountFiles() {
  const { t } = useTranslation()
  const { form, isBatchMode } = useChannelEditorContext()

  const readFiles = async (event: ChangeEvent<HTMLInputElement>) => {
    const files = [...(event.target.files ?? [])]
    // Allow selecting the same file again.
    event.target.value = ''
    if (files.length === 0) {
      toast.info(t('Please upload key file(s)'))
      return
    }
    const keys: unknown[] = []
    for (const file of files) {
      try {
        keys.push(JSON.parse(await file.text()))
      } catch {
        toast.error(
          t('Failed to parse JSON file: {{name}}', { name: file.name })
        )
        return
      }
    }
    form.setValue('key', JSON.stringify(isBatchMode ? keys : keys[0]), {
      shouldDirty: true,
      shouldValidate: true,
    })
    toast.success(
      t('Parsed {{count}} service account file(s)', { count: keys.length })
    )
  }

  return (
    <FormItem>
      <FormLabel>{t('Service account JSON file(s)')}</FormLabel>
      <FormControl>
        <Input
          type='file'
          accept='.json,application/json'
          multiple={isBatchMode}
          onChange={readFiles}
        />
      </FormControl>
      <FormDescription>
        {isBatchMode
          ? t('Upload multiple JSON files in batch modes')
          : t('Upload a single service account JSON file')}
      </FormDescription>
      <FormMessage />
    </FormItem>
  )
}
