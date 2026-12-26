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
import { ArrowRightLeft, MessageSquareWarning } from 'lucide-react'
import { useId } from 'react'
import { useFormContext, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { SettingsSwitchField } from '@/features/system-settings/components/settings-form-layout'

import {
  CLAUDE_FIELD_PASSTHROUGH_TYPES,
  CLAUDE_NATIVE_CHANNELS,
  FIELD_PASSTHROUGH_TYPES,
  OPENAI_FIELD_PASSTHROUGH_TYPES,
} from '../constants'
import { CHANNEL_TYPE_ADVANCED_CUSTOM } from '../lib/advanced-custom'
import type { ChannelConfigurationStatus } from '../lib/channel-configuration'
import type { ChannelFormValues } from '../lib/channel-form'
import {
  getHeaderPassthroughState,
  setHeaderPassthrough,
} from '../lib/header-passthrough'
import { ChannelConfigurationCard } from './drawers/channel-configuration-card'

const CHANNEL_TYPE_ANTHROPIC = 14

type ChannelPassthroughSettingsProps = {
  channelType: number
  /** A plugin channel without relay routes forwards no client requests. */
  relaysRequests: boolean
  disabled: boolean
  statuses: Record<'passthrough' | 'claudeRequests', ChannelConfigurationStatus>
}

type Forwarded = { headers: boolean; body: boolean }

type RequestFieldSwitch = {
  name:
    | 'allow_service_tier'
    | 'disable_store'
    | 'allow_safety_identifier'
    | 'allow_include_obfuscation'
    | 'allow_inference_geo'
    | 'allow_speed'
  field: string
  description: string
  offered: boolean
}

/**
 * Everything a channel forwards untouched, in one place: the client's headers
 * and body, and the request fields the gateway otherwise removes. What only
 * concerns Claude-format requests has its own block.
 */
export function ChannelPassthroughSettings(
  props: ChannelPassthroughSettingsProps
) {
  const { t } = useTranslation()
  const id = useId()
  const form = useFormContext<ChannelFormValues>()
  const values = useWatch({ control: form.control })
  const headerRule = getHeaderPassthroughState(values.header_override)
  // The server withholds stored header values and reports the rule as a flag.
  const headersWithheld =
    !values.header_override?.trim() &&
    values.header_passthrough_enabled !== undefined
  const forwarded: Forwarded = {
    headers: headersWithheld
      ? values.header_passthrough_enabled === true
      : headerRule === 'enabled',
    body: values.pass_through_body_enabled === true,
  }
  const setSwitch = (
    name:
      | RequestFieldSwitch['name']
      | 'pass_through_body_enabled'
      | 'header_passthrough_enabled'
      | 'claude_native_passthrough'
      | 'claude_beta_query',
    value: boolean
  ) => form.setValue(name, value, { shouldDirty: true, shouldValidate: true })
  const forward = (next: Forwarded) => {
    if (next.body !== forwarded.body) {
      setSwitch('pass_through_body_enabled', next.body)
    }
    if (next.headers === forwarded.headers) return
    if (headersWithheld) {
      setSwitch('header_passthrough_enabled', next.headers)
      return
    }
    const override = setHeaderPassthrough(values.header_override, next.headers)
    // An empty object clears stored headers; an empty text means "withheld".
    const cleared = values.header_passthrough_enabled === undefined ? '' : '{}'
    form.setValue('header_override', override || cleared, {
      shouldDirty: true,
      shouldValidate: true,
    })
  }

  const modes = [
    {
      value: 'off',
      forwards: { headers: false, body: false },
      label: t('Off'),
      description: t(
        'The gateway handles requests as usual. Right for most channels.'
      ),
    },
    {
      value: 'headers',
      forwards: { headers: true, body: false },
      label: t('Request headers only'),
      description: t(
        'For upstreams that only accept clients such as Codex or Claude Code.'
      ),
    },
    {
      value: 'body',
      forwards: { headers: false, body: true },
      label: t('Request body only'),
      description: t(
        "Keeps fields the gateway does not know yet. The client must use the upstream's own format."
      ),
    },
    {
      value: 'all',
      forwards: { headers: true, body: true },
      label: t('Request headers and body'),
      description: t('Sends both exactly as the client wrote them.'),
    },
  ]
  const mode = modes.find(
    (option) =>
      option.forwards.headers === forwarded.headers &&
      option.forwards.body === forwarded.body
  )
  const effects: string[] = []
  if (forwarded.headers) {
    effects.push(
      t(
        'The upstream sees client details such as User-Agent and IP address. Keys and cookies are never sent.'
      ),
      t('Values set in Request Header Override still apply.')
    )
  }
  if (forwarded.body) {
    effects.push(
      t(
        'Model redirect, system prompt, format conversion and field removal no longer apply.'
      ),
      t(
        'Parameter override still applies, except to Gemini-format and rerank requests.'
      )
    )
    if (props.channelType === CHANNEL_TYPE_ADVANCED_CUSTOM) {
      effects.push(
        t(
          'Channel-level body passthrough applies to all routes. Requests to routes that require format conversion will fail. To enable passthrough for selected routes only, use the route-level switches instead.'
        )
      )
    }
  }

  const openaiFields = OPENAI_FIELD_PASSTHROUGH_TYPES.has(props.channelType)
  const claudeFields = CLAUDE_FIELD_PASSTHROUGH_TYPES.has(props.channelType)
  const fields: RequestFieldSwitch[] = [
    {
      name: 'allow_service_tier',
      field: 'service_tier',
      description: t('Can change what the upstream charges.'),
      offered: FIELD_PASSTHROUGH_TYPES.has(props.channelType),
    },
    {
      name: 'disable_store',
      field: 'store',
      description: t('Lets the upstream keep the response. Codex may need it.'),
      offered: openaiFields,
    },
    {
      name: 'allow_safety_identifier',
      field: 'safety_identifier',
      description: t('Lets the upstream recognize your customer.'),
      offered: openaiFields,
    },
    {
      name: 'allow_include_obfuscation',
      field: 'include_obfuscation',
      description: t('Lets the client turn off stream obfuscation.'),
      offered: openaiFields,
    },
    {
      name: 'allow_inference_geo',
      field: 'inference_geo',
      description: t('Chooses the region where Claude runs.'),
      offered: openaiFields || props.channelType === CHANNEL_TYPE_ANTHROPIC,
    },
    {
      name: 'allow_speed',
      field: 'speed',
      description: t("Switches Claude's speed mode, which can cost more."),
      offered: claudeFields,
    },
  ]
  const offeredFields = fields.filter((field) => field.offered)

  return (
    <>
      {(props.relaysRequests || forwarded.body || forwarded.headers) && (
        <ChannelConfigurationCard
          title={t('Pass-through')}
          icon={<ArrowRightLeft className='size-4' />}
          status={props.statuses.passthrough}
          disabled={props.disabled}
        >
          <p id={`${id}-description`} className='text-muted-foreground text-sm'>
            {t('Choose which parts of a request reach the upstream unchanged.')}
          </p>
          <RadioGroup
            value={mode?.value}
            onValueChange={(value) => {
              const next = modes.find((option) => option.value === value)
              if (next) forward(next.forwards)
            }}
            disabled={props.disabled || headerRule === 'invalid'}
            aria-label={t('Pass-through')}
            aria-describedby={`${id}-description`}
            className='sm:grid-cols-2'
          >
            {modes.map((option) => (
              <label
                key={option.value}
                className='has-data-checked:border-primary flex cursor-pointer items-start gap-3 rounded-lg border p-3 has-data-disabled:cursor-not-allowed has-data-disabled:opacity-60'
              >
                <RadioGroupItem
                  className='mt-0.5'
                  value={option.value}
                  aria-label={option.label}
                />
                <span className='min-w-0 space-y-0.5'>
                  <span className='block text-sm font-medium'>
                    {option.label}
                  </span>
                  <span className='text-muted-foreground block text-xs leading-5'>
                    {option.description}
                  </span>
                </span>
              </label>
            ))}
          </RadioGroup>
          {headerRule === 'invalid' && (
            <p role='alert' className='text-destructive text-sm'>
              {t('Fix the Request Header Override JSON first')}
            </p>
          )}
          {effects.length > 0 && (
            <ul
              aria-label={t('What changes')}
              className='text-muted-foreground list-disc space-y-1 ps-5 text-sm'
            >
              {effects.map((effect) => (
                <li key={effect}>{effect}</li>
              ))}
            </ul>
          )}
          {!forwarded.body && offeredFields.length > 0 && (
            <div
              role='group'
              aria-labelledby={`${id}-fields`}
              className='border-t pt-4'
            >
              <h4 id={`${id}-fields`} className='text-sm font-medium'>
                {t('Fields to forward')}
              </h4>
              <p className='text-muted-foreground text-sm'>
                {t(
                  'The gateway removes switched-off fields before it sends a request.'
                )}
              </p>
              <div className='mt-1 grid gap-x-8 sm:grid-cols-2'>
                {offeredFields.map((field) => {
                  // Only `store` is saved as "removed" instead of "forwarded".
                  const inverted = field.name === 'disable_store'
                  return (
                    <SettingsSwitchField
                      key={field.name}
                      controlId={`${id}-${field.name}`}
                      label={<code>{field.field}</code>}
                      description={field.description}
                      checked={(values[field.name] === true) !== inverted}
                      onCheckedChange={(checked) =>
                        setSwitch(field.name, checked !== inverted)
                      }
                      disabled={props.disabled}
                    />
                  )
                })}
              </div>
            </div>
          )}
        </ChannelConfigurationCard>
      )}
      {CLAUDE_NATIVE_CHANNELS.includes(props.channelType) && (
        <ChannelConfigurationCard
          title={t('Claude-format requests')}
          icon={<MessageSquareWarning className='size-4' />}
          status={props.statuses.claudeRequests}
          disabled={props.disabled}
        >
          <div className='divide-border divide-y'>
            <SettingsSwitchField
              controlId={`${id}-claude-errors`}
              label={t("Keep the upstream's errors")}
              description={t(
                'On an error, the customer gets the status code, error type and request ID of the upstream, whatever the status code mapping says. Sensitive text is still removed.'
              )}
              checked={values.claude_native_passthrough === true}
              onCheckedChange={(checked) =>
                setSwitch('claude_native_passthrough', checked)
              }
              disabled={props.disabled}
            />
            {props.channelType === CHANNEL_TYPE_ANTHROPIC && (
              <SettingsSwitchField
                controlId={`${id}-claude-beta`}
                label={t('Always add ?beta=true')}
                description={t(
                  'When off, it is added only if the client sent it.'
                )}
                checked={values.claude_beta_query === true}
                onCheckedChange={(checked) =>
                  setSwitch('claude_beta_query', checked)
                }
                disabled={props.disabled}
              />
            )}
          </div>
        </ChannelConfigurationCard>
      )}
    </>
  )
}
