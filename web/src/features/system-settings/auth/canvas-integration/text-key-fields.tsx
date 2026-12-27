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
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'

import { SettingsCard } from '../../components/settings-card'
import {
  SettingsFormGrid,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../../components/settings-form-layout'
import { SettingsWhenOn } from '../../components/settings-when-on'

/** Matches the server's text-model allowlist bounds. */
export const MAX_TEXT_MODELS = 50
export const MAX_TEXT_MODEL_LENGTH = 128

export type CanvasTextKeyFormValues = {
  text_token_enabled: boolean
  text_token_name: string
  text_models: string
}

/** Settings for the second, text-model-only key issued on Canvas authorization. */
export function CanvasTextKeyFields() {
  const { t } = useTranslation()
  const form = useFormContext<CanvasTextKeyFormValues>()
  return (
    <SettingsCard
      title={t('Text API key')}
      description={t(
        'Also issue each member a key limited to text models for the Canvas Agent and text features. Usage is charged to the same account wallet.'
      )}
    >
      <SettingsFormGrid>
        <FormField
          control={form.control}
          name='text_token_enabled'
          render={({ field }) => (
            <SettingsSwitchItem>
              <SettingsSwitchContent>
                <FormLabel>{t('Also create a text API key')}</FormLabel>
                <FormDescription>
                  {t(
                    "Created on the member's next Canvas authorization. Saving with this off deletes the text keys already issued."
                  )}
                </FormDescription>
              </SettingsSwitchContent>
              <FormControl>
                <Switch
                  checked={field.value}
                  onCheckedChange={field.onChange}
                />
              </FormControl>
            </SettingsSwitchItem>
          )}
        />
        <SettingsWhenOn
          control={form.control}
          name='text_token_enabled'
          fields={['text_token_name', 'text_models']}
        >
          <FormField
            control={form.control}
            name='text_token_name'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Text API key name')}</FormLabel>
                <FormControl>
                  <Input {...field} autoComplete='off' />
                </FormControl>
                <FormDescription>
                  {t('Use a different name from the Canvas API key.')}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='text_models'
            render={({ field }) => (
              <FormItem className='lg:col-span-2'>
                <FormLabel>{t('Text models')}</FormLabel>
                <FormControl>
                  <Textarea {...field} rows={4} className='font-mono' />
                </FormControl>
                <FormDescription>
                  {t(
                    'One text model per line, up to 50; image, video, audio and embedding models are rejected. Issued keys keep their model limits, and Canvas offers only listed models those limits allow.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
        </SettingsWhenOn>
      </SettingsFormGrid>
    </SettingsCard>
  )
}
