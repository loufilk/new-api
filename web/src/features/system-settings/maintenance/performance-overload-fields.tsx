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
import type { Control } from 'react-hook-form'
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

import { SettingsSwitchField } from '../components/settings-form-layout'
import { safeNumberFieldProps } from '../utils/numeric-field'
import type { PerfFormInput, PerfFormValues } from './performance-shared'

type PerfFormControl = Control<PerfFormInput, unknown, PerfFormValues>

type IntegerSettingFieldProps = {
  control: PerfFormControl
  name:
    | 'performance_setting.monitor_go_memory_threshold'
    | 'performance_setting.body_memory_budget_mb'
    | 'performance_setting.body_read_grace_seconds'
    | 'performance_setting.body_read_min_rate_kb'
    | 'performance_setting.user_max_inflight'
    | 'performance_setting.arrears_reject_threshold'
  label: string
  description: string
  min: number
  max?: number
  disabled?: boolean
  className?: string
}

function IntegerSettingField(props: IntegerSettingFieldProps) {
  return (
    <FormField
      control={props.control}
      name={props.name}
      render={({ field }) => (
        <FormItem className={props.className}>
          <FormLabel>{props.label}</FormLabel>
          <FormControl>
            <Input
              type='number'
              min={props.min}
              max={props.max}
              step={1}
              {...safeNumberFieldProps(field)}
              disabled={props.disabled}
            />
          </FormControl>
          <FormDescription>{props.description}</FormDescription>
          <FormMessage />
        </FormItem>
      )}
    />
  )
}

type GoMemoryThresholdFieldProps = {
  control: PerfFormControl
  disabled: boolean
  className?: string
}

/** Sits in the monitor threshold grid, next to the CPU / memory / disk ones. */
export function GoMemoryThresholdField(props: GoMemoryThresholdFieldProps) {
  const { t } = useTranslation()
  return (
    <IntegerSettingField
      control={props.control}
      name='performance_setting.monitor_go_memory_threshold'
      label={t('Go Memory Threshold (%)')}
      description={t(
        'New Relay requests are refused with 503 once the memory the Go runtime cannot free (live heap and stacks) reaches this share of GOMEMLIMIT. 0 turns this check off.'
      )}
      min={0}
      max={100}
      disabled={props.disabled}
      className={props.className}
    />
  )
}

type OverloadProtectionFieldsProps = {
  control: PerfFormControl
}

export function OverloadProtectionFields(props: OverloadProtectionFieldsProps) {
  const { t } = useTranslation()
  return (
    <>
      <div>
        <h4 className='font-medium'>{t('Overload Protection')}</h4>
        <p className='text-muted-foreground mt-1 text-xs'>
          {t(
            'Limits that stop large request bodies, slow uploads, or one user from using up the memory and connections of the gateway.'
          )}
        </p>
      </div>

      <div className='grid grid-cols-1 gap-4 md:grid-cols-3'>
        <IntegerSettingField
          control={props.control}
          name='performance_setting.body_memory_budget_mb'
          label={t('Request Body Memory Budget (MB)')}
          description={t(
            'Most memory that request bodies may hold. Over it, a body goes to the disk cache if that is enabled; otherwise the request is refused with 503. 0 sets it automatically (half of GOMEMLIMIT, or a quarter of the container memory limit when GOMEMLIMIT is not set); -1 removes the limit.'
          )}
          min={-1}
        />
        <IntegerSettingField
          control={props.control}
          name='performance_setting.body_read_grace_seconds'
          label={t('Upload Grace Period (seconds)')}
          description={t(
            'A request body may take this long plus its size divided by the minimum upload rate; slower uploads get 408. The minimum grace period is 1 second.'
          )}
          min={1}
        />
        <IntegerSettingField
          control={props.control}
          name='performance_setting.body_read_min_rate_kb'
          label={t('Minimum Upload Rate (KB/s)')}
          description={t(
            'Slowest upload speed a request body may average after the grace period. 0 turns the upload time limit off.'
          )}
          min={0}
        />
        <IntegerSettingField
          control={props.control}
          name='performance_setting.user_max_inflight'
          label={t('Max Requests in Progress per User')}
          description={t(
            'Requests one user may have in progress at the same time per gateway instance; further ones get 429. With multiple instances behind a load balancer, a user can hold up to the limit on each instance. 0 means no limit.'
          )}
          min={0}
        />
        <IntegerSettingField
          control={props.control}
          name='performance_setting.arrears_reject_threshold'
          label={t('Exhausted Balance Refusal Threshold')}
          description={t(
            'After this many requests from one user are refused for an exhausted balance within 10 seconds, further ones are refused before their body is read. 0 turns this off.'
          )}
          min={0}
        />
      </div>

      <FormField
        control={props.control}
        name='performance_setting.body_memory_first_enabled'
        render={({ field }) => (
          <SettingsSwitchField
            controlId='body-memory-first-enabled'
            label={t('Keep Large Request Bodies in Memory')}
            description={t(
              'Request bodies at or above the disk cache threshold stay in memory while the request body memory budget has room and go to the disk cache only when it has none; when off, every such body is written to the disk cache. It has an effect only with the disk cache enabled and a memory budget in force (not -1).'
            )}
            checked={field.value}
            onCheckedChange={field.onChange}
          />
        )}
      />

      <FormField
        control={props.control}
        name='performance_setting.release_request_payload_enabled'
        render={({ field }) => (
          <SettingsSwitchField
            controlId='release-request-payload-enabled'
            label={t('Release Decoded Request Data')}
            description={t(
              'For requests over 1 MB, the gateway frees decoded messages, inputs and tools after building the upstream request and decodes the stored body again on retry, but keeps the decoded data in memory for the entire request when this setting is off.'
            )}
            checked={field.value}
            onCheckedChange={field.onChange}
          />
        )}
      />
    </>
  )
}
