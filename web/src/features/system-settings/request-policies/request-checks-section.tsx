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
import { zodResolver } from '@hookform/resolvers/zod'
import { useWatch, useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import * as z from 'zod'

import { Alert, AlertDescription } from '@/components/ui/alert'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'

import {
  SettingsControlGroup,
  SettingsControlChildren,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsSaveForm } from '../components/settings-save'
import { SettingsSection } from '../components/settings-section'
import { SettingsWhenOn } from '../components/settings-when-on'
import { useResetForm } from '../hooks/use-reset-form'
import {
  sensitiveExemptGroupsSchema,
  normalizeSensitiveExemptGroups,
} from '../utils/public-policy-fields'
import { useSavePolicy } from './use-save-policy'

const sensitiveSchema = z.object({
  CheckSensitiveEnabled: z.boolean(),
  CheckSensitiveOnPromptEnabled: z.boolean(),
  SensitiveWords: z.string().optional(),
  SensitiveCheckExemptGroups: sensitiveExemptGroupsSchema,
})

type SensitiveFormValues = z.infer<typeof sensitiveSchema>

type RequestChecksSectionProps = {
  defaultValues: SensitiveFormValues
}

export function RequestChecksSection({
  defaultValues,
}: RequestChecksSectionProps) {
  const { t } = useTranslation()
  const updateOption = useSavePolicy()
  const form = useForm<SensitiveFormValues>({
    resolver: zodResolver(sensitiveSchema),
    defaultValues,
  })

  useResetForm(form, defaultValues)
  const [promptEnabled, sensitiveWords] = useWatch({
    control: form.control,
    name: ['CheckSensitiveOnPromptEnabled', 'SensitiveWords'],
  })

  const onSubmit = async (values: SensitiveFormValues) => {
    const normalizedDefaults = {
      ...defaultValues,
      SensitiveCheckExemptGroups: normalizeSensitiveExemptGroups(
        defaultValues.SensitiveCheckExemptGroups
      ),
    }
    const updates = Object.entries(values).filter(
      ([key, value]) =>
        value !== normalizedDefaults[key as keyof SensitiveFormValues]
    )

    if (updates.length === 0) return
    await updateOption.mutateAsync(
      Object.fromEntries(
        updates.map(([key, value]) => [key, String(value ?? '')])
      )
    )
  }

  return (
    <SettingsSection title={t('Request checks')}>
      <p className='text-muted-foreground text-sm'>
        {t('Source: global settings. Changes take effect after saving.')}
      </p>
      <h3 className='text-sm font-medium'>{t('Request text filtering')}</h3>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Checks text extracted from supported requests against keywords, ignoring case. A match rejects the request before upstream processing and does not affect channel health. Images, audio and generated responses are not checked.'
        )}
      </p>
      <Form {...form}>
        <SettingsSaveForm form={form} onSubmit={onSubmit}>
          <SettingsControlGroup>
            <FormField
              control={form.control}
              name='CheckSensitiveEnabled'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Enable filtering')}</FormLabel>
                    <FormDescription>
                      {t(
                        'Blocks messages when sensitive keywords are detected.'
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
              name='CheckSensitiveEnabled'
              fields={['CheckSensitiveOnPromptEnabled']}
            >
              <SettingsControlChildren>
                <FormField
                  control={form.control}
                  name='CheckSensitiveOnPromptEnabled'
                  render={({ field }) => (
                    <SettingsSwitchItem>
                      <SettingsSwitchContent>
                        <FormLabel>{t('Inspect user prompts')}</FormLabel>
                        <FormDescription>
                          {t(
                            'When enabled, prompts are scanned before reaching upstream models.'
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
              </SettingsControlChildren>
            </SettingsWhenOn>
          </SettingsControlGroup>

          <SettingsWhenOn
            control={form.control}
            name='CheckSensitiveEnabled'
            fields={['SensitiveCheckExemptGroups', 'SensitiveWords']}
          >
            <Alert>
              <AlertDescription>
                {promptEnabled && sensitiveWords?.trim()
                  ? t(
                      'Prompt text filtering is active with the current form values.'
                    )
                  : t(
                      'Prompt text filtering needs both switches enabled and a non-empty keyword list.'
                    )}
              </AlertDescription>
            </Alert>

            <FormField
              control={form.control}
              name='SensitiveCheckExemptGroups'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>
                    {t('Groups exempt from local keyword checks')}
                  </FormLabel>
                  <FormControl>
                    <Textarea
                      rows={4}
                      placeholder={t(
                        'Enter one exact group name per line, for example 破甲'
                      )}
                      {...field}
                    />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Empty by default. Only the authorized group actually selected for each attempt is exempt. Auto retries into other groups are checked. This does not disable upstream provider moderation.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='SensitiveWords'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Blocked keywords')}</FormLabel>
                  <FormControl>
                    <Textarea
                      rows={12}
                      placeholder={t('Enter one keyword per line')}
                      {...field}
                    />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Each line represents one keyword. Leave blank to disable the list but keep the switch states.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          </SettingsWhenOn>
        </SettingsSaveForm>
      </Form>
    </SettingsSection>
  )
}
