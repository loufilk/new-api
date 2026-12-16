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
import { AlertTriangle } from 'lucide-react'
import { type ReactNode, useId, useState } from 'react'
import { type UseFormReturn, useFormContext, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { FieldGroup } from '@/components/ui/field'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { SettingsSwitchField } from '@/features/system-settings/components/settings-form-layout'
import { ChannelHealthSource } from '@/features/system-settings/request-policies/related-policy-link'
import { cn } from '@/lib/utils'

import type { TaskPluginOption } from '../api'
import { CHANNEL_TYPE_TASK_PLUGIN, CLAUDE_NATIVE_CHANNELS } from '../constants'
import { supportsEmptyStreamWaiver } from '../lib/channel-configuration'
import type { ChannelFormValues } from '../lib/channel-form'
import {
  getHeaderPassthroughState,
  setHeaderPassthrough,
} from '../lib/header-passthrough'
import { isBuiltinChannelModelFetchable } from '../lib/model-discovery-capability'
import { supportsResponsesWebSocket } from '../lib/responses-websocket'
import type { PassthroughKind } from './dialogs/passthrough-warning-dialog'

type ChannelQuickOptionsProps = {
  channelType: number
  /** Overrides the channel type rule, e.g. for a plugin with relay routes. */
  modelFetchable?: boolean
  /** Overrides the channel type rule, e.g. for a plugin that can serve it. */
  responsesWebsocket?: boolean
  /** A plugin can serve ordinary relay routes as well as asynchronous tasks. */
  plugin?: TaskPluginOption
  sensitiveLocked: boolean
  disabled: boolean
  /**
   * `stacked` is the full list with descriptions used inside the form;
   * `inline` is a compact toggle strip for the drawer header on wide screens.
   */
  layout?: 'stacked' | 'inline'
  className?: string
  /** Required when rendered outside the form provider, e.g. in the drawer header. */
  form?: UseFormReturn<ChannelFormValues>
  /**
   * Asks the user to acknowledge the consequences before a passthrough option
   * is switched on. Resolves `false` when they decline; switching off never asks.
   */
  confirmEnablePassthrough: (kind: PassthroughKind) => Promise<boolean>
}

type QuickOption = {
  key: string
  label: string
  description: ReactNode
  checked: boolean
  onCheckedChange: (value: boolean) => void
  disabled: boolean
  /** Shows the switch in the warning color while it is on. */
  warnWhenOn?: boolean
}

const WARNING_SWITCH_CLASS = 'data-checked:bg-warning'

export function ChannelQuickOptions(props: ChannelQuickOptionsProps) {
  const { t } = useTranslation()
  const id = useId()
  const formContext = useFormContext<ChannelFormValues>()
  const form = props.form ?? formContext
  const [
    passthrough,
    claudeNative,
    headerOverride,
    headerPassthrough,
    autoBan,
    modelCheck,
    websocket,
    noChargeEmptyFailure,
    advancedCustom,
    baseUrl,
  ] = useWatch({
    control: form.control,
    name: [
      'pass_through_body_enabled',
      'claude_native_passthrough',
      'header_override',
      'header_passthrough_enabled',
      'auto_ban',
      'upstream_model_update_check_enabled',
      'responses_websocket_enabled',
      'no_charge_empty_failure',
      'advanced_custom',
      'base_url',
    ],
  })
  const [noChargeConfirmOpen, setNoChargeConfirmOpen] = useState(false)
  const sensitiveDisabled = props.sensitiveLocked || props.disabled
  const canWaive = supportsEmptyStreamWaiver(
    props.channelType,
    props.plugin,
    advancedCustom
  )
  const waiverScope = t(
    'Only supported HTTP text streams that end normally with a confirmed zero upstream event count and no billable usage qualify. Timeouts, cancellations and pending tasks are excluded.'
  )
  const waiverDescription =
    props.channelType === 33
      ? `${waiverScope} ${t('On Amazon Bedrock, only Claude streams qualify, not Nova.')}`
      : waiverScope
  const setOption = (
    name:
      | 'pass_through_body_enabled'
      | 'claude_native_passthrough'
      | 'header_passthrough_enabled'
      | 'upstream_model_update_check_enabled'
      | 'responses_websocket_enabled'
      | 'no_charge_empty_failure',
    value: boolean
  ) => form.setValue(name, value, { shouldDirty: true, shouldValidate: true })
  // Withheld headers are edited via the flag. A manually supplied JSON
  // replacement (or a new channel) continues to use the raw editor.
  const headerPassthroughState = getHeaderPassthroughState(headerOverride)
  const applyHeaderPassthrough = (value: boolean) => {
    const raw = form.getValues('header_override')
    if (!raw?.trim() && headerPassthrough !== undefined) {
      setOption('header_passthrough_enabled', value)
      return
    }
    const next = setHeaderPassthrough(raw, value)
    form.setValue(
      'header_override',
      next || (headerPassthrough !== undefined ? '{}' : ''),
      { shouldDirty: true, shouldValidate: true }
    )
  }

  const options: QuickOption[] = []
  if (props.channelType !== CHANNEL_TYPE_TASK_PLUGIN) {
    options.push({
      key: 'passthrough',
      label: t('Pass Through Body'),
      description: t(
        'Preserve upstream-specific fields when API formats match; bypasses model redirect, parameter override and format conversion'
      ),
      checked: passthrough === true,
      onCheckedChange: (value) => {
        if (!value) {
          setOption('pass_through_body_enabled', false)
          return
        }
        void props.confirmEnablePassthrough('body').then((confirmed) => {
          if (confirmed) setOption('pass_through_body_enabled', true)
        })
      },
      disabled: sensitiveDisabled,
    })
    options.push({
      key: 'passthrough-headers',
      label: t('Pass Through Request Headers'),
      description:
        headerPassthroughState === 'invalid'
          ? t('Fix the Request Header Override JSON first')
          : t(
              'Enable when the upstream needs client information from Codex or Claude Code headers; may expose client information'
            ),
      checked:
        !headerOverride?.trim() && headerPassthrough !== undefined
          ? headerPassthrough
          : headerPassthroughState === 'enabled',
      onCheckedChange: (value) => {
        if (!value) {
          applyHeaderPassthrough(false)
          return
        }
        void props.confirmEnablePassthrough('headers').then((confirmed) => {
          if (confirmed) applyHeaderPassthrough(true)
        })
      },
      disabled: sensitiveDisabled || headerPassthroughState === 'invalid',
    })
  }

  if (CLAUDE_NATIVE_CHANNELS.includes(props.channelType)) {
    options.push({
      key: 'claude-native',
      label: t('Claude native passthrough'),
      description: t(
        'For Claude Messages errors, preserve the upstream HTTP status, error type, safe message and available request ID. Body and header settings are independent.'
      ),
      checked: claudeNative === true,
      onCheckedChange: (value) => setOption('claude_native_passthrough', value),
      disabled: sensitiveDisabled,
    })
  }

  // Never hide an existing opt-in, even if a plugin is missing or its
  // capabilities could not be loaded. It can be removed but not newly enabled.
  if (canWaive || noChargeEmptyFailure === true) {
    options.push({
      key: 'no-charge-empty-failure',
      label: t("Don't charge for verified empty streams"),
      description: canWaive
        ? waiverDescription
        : t(
            'This waiver is saved, but support is unconfirmed for this provider. Turn it off to remove it.'
          ),
      checked: noChargeEmptyFailure === true,
      warnWhenOn: true,
      onCheckedChange: (value) => {
        if (value) {
          if (canWaive) setNoChargeConfirmOpen(true)
          return
        }
        setOption('no_charge_empty_failure', false)
      },
      disabled: sensitiveDisabled,
    })
  }

  // Waiving these failures leaves the operator paying any upstream charge for
  // them, so switching it on needs the same acknowledgement as passthrough.
  const noChargeConfirmDialog = (
    <ConfirmDialog
      open={noChargeConfirmOpen}
      onOpenChange={setNoChargeConfirmOpen}
      title={
        <span className='text-destructive flex items-center gap-2'>
          <AlertTriangle className='size-5 shrink-0' aria-hidden='true' />
          {t('Waive charges for verified empty streams?')}
        </span>
      }
      desc={
        <div className='text-destructive space-y-1 text-sm font-semibold'>
          <p className='text-foreground font-normal'>{waiverDescription}</p>
          {/* Repeated on purpose so the risk is not skimmed past. */}
          {[0, 1, 2].map((line) => (
            <p key={line} aria-hidden={line > 0 || undefined}>
              {t('The upstream may still bill; you cover the loss yourself')}
            </p>
          ))}
        </div>
      }
      confirmText={t('OK, I understand the risk of loss')}
      destructive
      handleConfirm={() => {
        if (canWaive && !sensitiveDisabled) {
          setOption('no_charge_empty_failure', true)
        }
        setNoChargeConfirmOpen(false)
      }}
    />
  )
  options.push({
    key: 'auto-ban',
    label: t('Auto-disable channel'),
    description: <ChannelHealthSource autoBan={(autoBan ?? 1) === 1} />,
    checked: (autoBan ?? 1) === 1,
    onCheckedChange: (value) =>
      form.setValue('auto_ban', value ? 1 : 0, {
        shouldDirty: true,
        shouldValidate: true,
      }),
    disabled: props.disabled,
  })
  if (
    props.modelFetchable ??
    isBuiltinChannelModelFetchable({
      type: props.channelType,
      base_url: baseUrl,
    })
  ) {
    options.push({
      key: 'model-check',
      label: t('Detect model updates'),
      description: t('Check for new upstream models'),
      checked: modelCheck === true,
      onCheckedChange: (value) =>
        setOption('upstream_model_update_check_enabled', value),
      disabled: sensitiveDisabled,
    })
  }
  if (
    props.responsesWebsocket ??
    supportsResponsesWebSocket(props.channelType)
  ) {
    options.push({
      key: 'websocket',
      label: t('Responses WebSocket'),
      description: t('Requires upstream WebSocket support'),
      checked: websocket === true,
      onCheckedChange: (value) =>
        setOption('responses_websocket_enabled', value),
      disabled: sensitiveDisabled,
    })
  }

  if (props.layout === 'inline') {
    return (
      <>
        <div
          role='group'
          aria-label={t('Quick options')}
          className={cn('flex flex-wrap items-center gap-2', props.className)}
        >
          {options.map((option) => (
            <div
              key={option.key}
              title={
                typeof option.description === 'string'
                  ? option.description
                  : undefined
              }
              className={cn(
                'border-border/60 bg-muted/30 flex items-center gap-2 rounded-md border px-2.5 py-1.5',
                option.warnWhenOn &&
                  option.checked &&
                  'border-warning/50 bg-warning/10'
              )}
            >
              <Switch
                id={`${id}-${option.key}`}
                size='sm'
                checked={option.checked}
                onCheckedChange={option.onCheckedChange}
                disabled={option.disabled}
                className={option.warnWhenOn ? WARNING_SWITCH_CLASS : undefined}
              />
              <Label
                htmlFor={`${id}-${option.key}`}
                className='cursor-pointer text-xs font-medium'
              >
                {option.label}
              </Label>
            </div>
          ))}
        </div>
        {noChargeConfirmDialog}
      </>
    )
  }

  return (
    <>
      <section
        role='group'
        aria-labelledby={`${id}-title`}
        className={cn(
          'border-border/60 @container border-t px-4 pt-4 pb-2',
          props.className
        )}
      >
        <h3 id={`${id}-title`} className='mb-1 text-sm font-semibold'>
          {t('Quick options')}
        </h3>
        <FieldGroup className='grid gap-x-6 gap-y-0 @sm:grid-cols-2'>
          {options.map((option) => (
            <SettingsSwitchField
              key={option.key}
              controlId={`${id}-${option.key}`}
              checked={option.checked}
              onCheckedChange={option.onCheckedChange}
              label={option.label}
              description={option.description}
              disabled={option.disabled}
              switchClassName={
                option.warnWhenOn ? WARNING_SWITCH_CLASS : undefined
              }
            />
          ))}
        </FieldGroup>
      </section>
      {noChargeConfirmDialog}
    </>
  )
}
