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
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Separator } from '@/components/ui/separator'
import { Switch } from '@/components/ui/switch'

import {
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsSaveForm } from '../components/settings-save'
import { SettingsSection } from '../components/settings-section'
import { SettingsWhenOn } from '../components/settings-when-on'
import { useResetForm } from '../hooks/use-reset-form'
import { useUpdateOption } from '../hooks/use-update-option'
import { publicModelOwnerSchema } from '../utils/public-policy-fields'
import { ConversionRuleFields, LinesField } from './json-fields/fields'
import {
  conversionRuleFormat,
  jsonSetting,
  linesFormat,
  storedJson,
} from './json-fields/formats'
import { JsonField } from './json-fields/json-field'

const schema = z.object({
  PublicModelOwnedBy: publicModelOwnerSchema,
  global: z.object({
    pass_through_request_enabled: z.boolean(),
    thinking_model_blacklist: jsonSetting(linesFormat),
    chat_completions_to_responses_policy: jsonSetting(conversionRuleFormat),
  }),
  general_setting: z.object({
    ping_interval_enabled: z.boolean(),
    ping_interval_seconds: z.coerce.number().min(1),
  }),
})

type GlobalModelSettingsFormValues = z.output<typeof schema>
type GlobalModelSettingsFormInput = z.input<typeof schema>

type FlatGlobalModelSettings = {
  PublicModelOwnedBy: string
  'global.pass_through_request_enabled': boolean
  'global.thinking_model_blacklist': string
  'global.chat_completions_to_responses_policy': string
  'general_setting.ping_interval_enabled': boolean
  'general_setting.ping_interval_seconds': number
}

const flattenGlobalValues = (
  values: GlobalModelSettingsFormValues
): FlatGlobalModelSettings => ({
  PublicModelOwnedBy: values.PublicModelOwnedBy.trim() || 'chuanapi',
  'global.pass_through_request_enabled':
    values.global.pass_through_request_enabled,
  'global.thinking_model_blacklist': storedJson(
    values.global.thinking_model_blacklist,
    '[]'
  ),
  'global.chat_completions_to_responses_policy': storedJson(
    values.global.chat_completions_to_responses_policy,
    '{}'
  ),
  'general_setting.ping_interval_enabled':
    values.general_setting.ping_interval_enabled,
  'general_setting.ping_interval_seconds':
    values.general_setting.ping_interval_seconds,
})

type GlobalSettingsCardProps = {
  defaultValues: GlobalModelSettingsFormValues
}

export function GlobalSettingsCard({ defaultValues }: GlobalSettingsCardProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()

  const form = useForm<
    GlobalModelSettingsFormInput,
    unknown,
    GlobalModelSettingsFormValues
  >({
    resolver: zodResolver(schema),
    defaultValues: defaultValues as GlobalModelSettingsFormInput,
  })

  useResetForm(form, defaultValues as GlobalModelSettingsFormInput)

  const onSubmit = async (values: GlobalModelSettingsFormValues) => {
    const flattenedDefaults = flattenGlobalValues(defaultValues)
    const flattenedValues = flattenGlobalValues(values)
    const updates = Object.entries(flattenedValues).filter(
      ([key, value]) =>
        value !== flattenedDefaults[key as keyof FlatGlobalModelSettings]
    )

    if (updates.length === 0) {
      toast.info(t('No changes to save'))
      return
    }

    for (const [key, value] of updates) {
      await updateOption.mutateAsync({ key, value })
    }
  }

  return (
    <SettingsSection title={t('Global Model Configuration')}>
      <Form {...form}>
        <SettingsSaveForm form={form} onSubmit={onSubmit}>
          <FormField
            control={form.control}
            name='PublicModelOwnedBy'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Public model owner')}</FormLabel>
                <FormControl>
                  <Input placeholder='chuanapi' {...field} />
                </FormControl>
                <FormDescription>
                  {t(
                    'Shown as owned_by in OpenAI model lists and details. Overrides channel labels; blank or invalid stored values use chuanapi. Anthropic and Gemini formats are unchanged.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='global.pass_through_request_enabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>
                    {t('Pass the request body through on every channel')}
                  </FormLabel>
                  <FormDescription>
                    {t(
                      'Overrides the pass-through setting of each channel. Usually keep this off and turn it on for single channels.'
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

          <JsonField
            control={form.control}
            name='global.thinking_model_blacklist'
            format={linesFormat}
            label={t('Models that skip thinking suffix processing')}
            description={
              <>
                {t('One entry per line.')}{' '}
                {t(
                  'Models listed here skip automatic -thinking / -nothinking suffix handling. Matched names are also exempt from @-modifier parsing and 400 validation. Prefix an entry with re: to match the full model name as a Go regular expression, for example re:.*@sha256:.*'
                )}
              </>
            }
          >
            {(editor) => (
              <LinesField
                {...editor}
                placeholder={'moonshotai/kimi-k2-thinking\nre:.*@sha256:.*'}
              />
            )}
          </JsonField>

          <Separator />

          <div className='space-y-4'>
            <div className='flex items-center gap-2'>
              <h3 className='text-base font-semibold'>
                {t('ChatCompletions -> Responses Compatibility')}
              </h3>
              <StatusBadge
                label={t('Preview')}
                variant='neutral'
                copyable={false}
              />
            </div>

            <Alert>
              <AlertTitle>{t('Warning')}</AlertTitle>
              <AlertDescription>
                {t(
                  'This feature is experimental. Configuration format and behavior may change.'
                )}
              </AlertDescription>
            </Alert>

            <JsonField
              control={form.control}
              name='global.chat_completions_to_responses_policy'
              format={conversionRuleFormat}
              label={t('Conversion rule')}
              description={t(
                'Applies when both the channel and the model match.'
              )}
            >
              {(editor) => <ConversionRuleFields {...editor} />}
            </JsonField>
          </div>

          <Separator />

          <FormField
            control={form.control}
            name='general_setting.ping_interval_enabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Keep-alive Ping')}</FormLabel>
                  <FormDescription>
                    {t(
                      'Periodically send ping frames to keep streaming connections active.'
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
            name='general_setting.ping_interval_enabled'
            fields={['general_setting.ping_interval_seconds']}
          >
            <FormField
              control={form.control}
              name='general_setting.ping_interval_seconds'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Ping Interval (seconds)')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={1}
                      className='w-24'
                      value={
                        field.value === undefined || field.value === null
                          ? ''
                          : String(field.value)
                      }
                      onChange={(event) => field.onChange(event.target.value)}
                      onBlur={field.onBlur}
                      name={field.name}
                      ref={field.ref}
                    />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Recommended to keep this high to avoid upstream throttling.'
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
