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
import { useQuery } from '@tanstack/react-query'
import { useId, useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { MultiSelect } from '@/components/multi-select'
import { FormControl } from '@/components/ui/form'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'
import { CHANNEL_TYPE_OPTIONS } from '@/features/channels/constants'
import { requireServerSuccess } from '@/lib/server-error-message'

import { getUpstreamChannels } from '../../api'
import { SettingsSwitchField } from '../../components/settings-form-layout'
import {
  SAFETY_CATEGORIES,
  SAFETY_LEVELS,
  safetyLevel,
  withSafetyLevel,
  type ConversionRule,
  type SafetyLevels,
} from './formats'
import { JsonFieldGroup } from './json-field'

type EditorProps<Content> = {
  content: Content
  onChange: (content: Content) => void
}

/** A list with one entry per line. */
export function LinesField(
  props: EditorProps<string> & { placeholder?: string }
) {
  return (
    <FormControl>
      <Textarea
        rows={Math.min(10, props.content.split('\n').length + 1)}
        className='font-mono text-sm'
        spellCheck={false}
        placeholder={props.placeholder}
        value={props.content}
        onChange={(event) => props.onChange(event.target.value)}
      />
    </FormControl>
  )
}

export function SafetyLevelFields(
  props: EditorProps<SafetyLevels> & { invalid: boolean }
) {
  const { t } = useTranslation()
  const id = useId()
  const known = new Set([
    'default',
    ...SAFETY_CATEGORIES.map((entry) => entry.value),
  ])
  const rows = [
    { value: 'default', label: t('All other categories') },
    ...SAFETY_CATEGORIES.map((entry) => ({
      value: entry.value,
      label: t(entry.label),
    })),
    // Stored for a category this page does not know.
    ...props.content
      .filter((entry) => !known.has(entry.category))
      .map((entry) => ({ value: entry.category, label: entry.category })),
  ]
  const fallback = safetyLevel(props.content, 'default') ?? 'OFF'
  const levelName = (level: string) => {
    const name = SAFETY_LEVELS.find((entry) => entry.value === level)?.label
    return name ? t(name) : level
  }

  return (
    <JsonFieldGroup>
      {rows.map((row) => {
        const isDefault = row.value === 'default'
        const stored = safetyLevel(props.content, row.value)
        const level = stored ?? (isDefault ? fallback : '')
        const isKnown =
          level === '' || SAFETY_LEVELS.some((entry) => entry.value === level)
        return (
          <div
            key={row.value}
            className='grid items-center gap-x-4 gap-y-1 sm:grid-cols-[minmax(0,14rem)_minmax(0,20rem)]'
          >
            <Label htmlFor={`${id}-${row.value}`} className='font-normal'>
              {row.label}
            </Label>
            <NativeSelect
              id={`${id}-${row.value}`}
              className='w-full'
              value={level}
              aria-invalid={(props.invalid && !isKnown) || undefined}
              onChange={(event) =>
                props.onChange(
                  withSafetyLevel(
                    props.content,
                    row.value,
                    event.target.value || null
                  )
                )
              }
            >
              {!isDefault && (
                <NativeSelectOption value=''>
                  {t('Same as all others ({{level}})', {
                    level: levelName(fallback),
                  })}
                </NativeSelectOption>
              )}
              {SAFETY_LEVELS.map((entry) => (
                <NativeSelectOption key={entry.value} value={entry.value}>
                  {t(entry.label)}
                </NativeSelectOption>
              ))}
              {!isKnown && (
                <NativeSelectOption value={level}>{level}</NativeSelectOption>
              )}
            </NativeSelect>
          </div>
        )
      })}
    </JsonFieldGroup>
  )
}

function useChannelOptions(enabled: boolean, selected: number[]) {
  const query = useQuery({
    queryKey: ['upstream-channels'],
    queryFn: async () => requireServerSuccess(await getUpstreamChannels()),
    enabled,
    meta: { errorToast: false },
  })
  const channels = query.data?.data
  return useMemo(() => {
    // The list ends with price sources, which are no channels.
    const options = (channels ?? [])
      .filter((channel) => channel.id > 0)
      .map((channel) => ({
        value: String(channel.id),
        label: `${channel.name} (#${channel.id})`,
      }))
    const listed = new Set(options.map((option) => option.value))
    // Deleted channels, or all of them when the list could not be loaded.
    const missing = selected
      .map(String)
      .filter((channel) => !listed.has(channel))
      .map((channel) => ({ value: channel, label: `#${channel}` }))
    return [...options, ...missing]
  }, [channels, selected])
}

function useChannelTypeOptions(selected: number[]) {
  const { t } = useTranslation()
  const options = CHANNEL_TYPE_OPTIONS.map((type) => ({
    value: String(type.value),
    label: t(type.label),
  }))
  const missing = selected
    .filter(
      (type) => !CHANNEL_TYPE_OPTIONS.some((known) => known.value === type)
    )
    .map((type) => ({ value: String(type), label: `#${type}` }))
  return [...options, ...missing]
}

export function ConversionRuleFields(props: EditorProps<ConversionRule>) {
  const { t } = useTranslation()
  const id = useId()
  const rule = props.content
  const picksChannels = rule.enabled && !rule.allChannels
  const channels = useChannelOptions(picksChannels, rule.channelIds)
  const channelTypes = useChannelTypeOptions(rule.channelTypes)
  const update = (change: Partial<ConversionRule>) =>
    props.onChange({ ...rule, ...change })

  return (
    <JsonFieldGroup>
      <SettingsSwitchField
        checked={rule.enabled}
        onCheckedChange={(enabled) => update({ enabled })}
        label={t('Convert chat requests')}
        description={t(
          'Requests in the Chat Completions format are sent to the channel in the Responses format.'
        )}
      />
      {rule.enabled && (
        <div className='grid gap-4'>
          <div className='grid gap-2'>
            <Label htmlFor={`${id}-scope`}>{t('Channels to convert')}</Label>
            <NativeSelect
              id={`${id}-scope`}
              className='w-full sm:w-64'
              value={rule.allChannels ? 'all' : 'selected'}
              onChange={(event) =>
                update({ allChannels: event.target.value === 'all' })
              }
            >
              <NativeSelectOption value='all'>
                {t('All channels')}
              </NativeSelectOption>
              <NativeSelectOption value='selected'>
                {t('Selected channels')}
              </NativeSelectOption>
            </NativeSelect>
          </div>
          {picksChannels && (
            <>
              <div className='grid gap-4 sm:grid-cols-2'>
                <div className='grid content-start gap-2'>
                  <Label htmlFor={`${id}-channels`}>{t('Channels')}</Label>
                  <MultiSelect
                    id={`${id}-channels`}
                    aria-label={t('Channels')}
                    options={channels}
                    selected={rule.channelIds.map(String)}
                    onChange={(ids) => update({ channelIds: ids.map(Number) })}
                    searchByLabel
                    placeholder={t('Select channels')}
                  />
                </div>
                <div className='grid content-start gap-2'>
                  <Label htmlFor={`${id}-types`}>{t('Channel types')}</Label>
                  <MultiSelect
                    id={`${id}-types`}
                    aria-label={t('Channel types')}
                    options={channelTypes}
                    selected={rule.channelTypes.map(String)}
                    onChange={(types) =>
                      update({ channelTypes: types.map(Number) })
                    }
                    searchByLabel
                    placeholder={t('Select channel types')}
                  />
                </div>
              </div>
              <p className='text-muted-foreground text-sm'>
                {rule.channelIds.length + rule.channelTypes.length === 0
                  ? t('No channel is selected yet, so nothing is converted.')
                  : t(
                      'A channel is converted when it is selected itself or by its type.'
                    )}
              </p>
            </>
          )}
          <div className='grid gap-2'>
            <Label htmlFor={`${id}-models`}>{t('Models to convert')}</Label>
            <Textarea
              id={`${id}-models`}
              aria-describedby={`${id}-models-hint`}
              rows={Math.min(10, rule.models.split('\n').length + 1)}
              className='font-mono text-sm'
              spellCheck={false}
              placeholder={'^gpt-4o.*$\n^gpt-5.*$'}
              value={rule.models}
              onChange={(event) => update({ models: event.target.value })}
            />
            <p
              id={`${id}-models-hint`}
              className='text-muted-foreground text-sm'
            >
              {rule.models.trim()
                ? t(
                    'One regular expression per line. ^gpt-5 matches every model whose name starts with gpt-5.'
                  )
                : t(
                    'No model is listed yet, so nothing is converted. Enter one regular expression per line, for example ^gpt-5.'
                  )}
            </p>
          </div>
        </div>
      )}
    </JsonFieldGroup>
  )
}
