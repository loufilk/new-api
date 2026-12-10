import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Input } from '@/components/ui/input'

import { SettingsCard } from '../components/settings-card'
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
import { SettingsFormField } from '../components/settings-form-layout'
import { safeNumberFieldProps } from '../utils/numeric-field'
import type { RoutingPolicyFormValues } from './routing-form'

export function RetrySection() {
  const { t } = useTranslation()
  const form = useFormContext<RoutingPolicyFormValues>()
  return (
    <SettingsCard title={t('Retry budget')} className='shadow-none'>
      <div className='space-y-4'>
        <SettingsFormField
          control={form.control}
          name='RetryTimes'
          label={t('Maximum retries')}
          description={t('Excludes the first attempt. Counted per group.')}
          render={({ field }) => (
            <Input
              type='number'
              min={0}
              max={99}
              step={1}
              {...safeNumberFieldProps(field)}
            />
          )}
        />
        <SettingsFormField
          control={form.control}
          name='AutomaticRetryStatusCodes'
          label={t('Auto-retry status codes')}
          description={t('2xx, 504 and 524 are always excluded.')}
          render={({ field }) => (
            <Input {...field} placeholder={t('e.g. 401, 403, 429, 500-599')} />
          )}
        />
      </div>
    </SettingsCard>
  )
}
