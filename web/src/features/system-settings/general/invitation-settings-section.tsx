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
import type { Resolver } from 'react-hook-form'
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
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'

import {
  SettingsFormGrid,
  SettingsFormGridItem,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsSaveForm } from '../components/settings-save'
import { SettingsSection } from '../components/settings-section'
import { SettingsWhenOn } from '../components/settings-when-on'
import { useSettingsForm } from '../hooks/use-settings-form'
import { useUpdateOption } from '../hooks/use-update-option'

const invitationSchema = z.object({
  AffiliateRewardEnabled: z.boolean(),
  AffiliateRewardRate: z.coerce.number().min(0).max(1),
})

type InvitationFormValues = z.infer<typeof invitationSchema>

export function InvitationSettingsSection(props: {
  defaultValues: InvitationFormValues
}) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const { form, submit } = useSettingsForm<InvitationFormValues>({
    resolver: zodResolver(invitationSchema) as Resolver<
      InvitationFormValues,
      unknown,
      InvitationFormValues
    >,
    defaultValues: props.defaultValues,
    onSubmit: async (_data, changedFields) => {
      for (const [key, value] of Object.entries(changedFields)) {
        await updateOption.mutateAsync({
          key,
          value: value as number | boolean,
        })
      }
    },
  })

  return (
    <SettingsSection title={t('Invitation Rewards')}>
      <Form {...form}>
        <SettingsSaveForm form={form} onSubmit={submit} tracksSavedValues>
          <SettingsFormGrid>
            <SettingsFormGridItem span='full'>
              <Alert>
                <AlertDescription>
                  {t(
                    'Only new accounts created through LinuxDO receive a one-time $3 signup bonus. Repeat logins and linking existing accounts do not qualify.'
                  )}
                </AlertDescription>
              </Alert>
            </SettingsFormGridItem>

            <FormField
              control={form.control}
              name='AffiliateRewardEnabled'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Referral Rewards')}</FormLabel>
                    <FormDescription>
                      {t(
                        'Reward inviters when referred users complete their first three online balance top-ups'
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
              name='AffiliateRewardEnabled'
              fields={['AffiliateRewardRate']}
            >
              <FormField
                control={form.control}
                name='AffiliateRewardRate'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Referral Reward Rate')}</FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={0}
                        max={1}
                        step={0.001}
                        value={field.value ?? ''}
                        onChange={(event) => {
                          const rate = event.currentTarget.valueAsNumber
                          field.onChange(Number.isNaN(rate) ? '' : rate)
                        }}
                        name={field.name}
                        onBlur={field.onBlur}
                        ref={field.ref}
                      />
                    </FormControl>
                    <FormDescription>
                      {t(
                        'Share of each qualifying online balance top-up credited as a pending referral reward'
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </SettingsWhenOn>
          </SettingsFormGrid>
        </SettingsSaveForm>
      </Form>
    </SettingsSection>
  )
}
