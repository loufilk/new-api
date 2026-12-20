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
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'

import { CHANNEL_TYPE_ADVANCED_CUSTOM } from '../../lib/advanced-custom'

export type PassthroughKind = 'body' | 'headers' | 'request'

type PassthroughWarningDialogProps = {
  channelType: number
  open: boolean
  /** Which passthrough option is about to be enabled. */
  kind: PassthroughKind | null
  onOpenChange: (open: boolean) => void
  handleConfirm: () => void
}

/**
 * Shown before a channel passthrough option is switched on. Passthrough
 * bypasses most of the gateway's request processing, so the user must
 * acknowledge which features stop working first.
 */
export function PassthroughWarningDialog(props: PassthroughWarningDialogProps) {
  const { t } = useTranslation()
  const isRequest = props.kind === 'request'
  const isBody = props.kind === 'body' || isRequest
  const title = (() => {
    if (isRequest) return t('Enable full request passthrough?')
    if (isBody) return t('Enable request body passthrough?')
    return t('Enable request header passthrough?')
  })()
  const useCase = (() => {
    if (isRequest) {
      return t(
        'Enable when the client and upstream use the same API format and the upstream needs the client request headers. Usually leave this off.'
      )
    }
    if (isBody) {
      return t(
        'Enable when the client and upstream use the same API format and you need to preserve upstream-specific or new fields the gateway does not yet support. Usually leave this off.'
      )
    }
    return t(
      'Enable when the upstream needs information from clients such as Codex or Claude Code, including User-Agent, client version or session headers. Usually leave this off.'
    )
  })()
  const intro = (() => {
    if (isRequest) {
      return t(
        'After enabling, the original request body and eligible client request headers are forwarded to the upstream:'
      )
    }
    if (isBody) {
      return t(
        'After enabling, the original request body is forwarded to the upstream without gateway rewriting:'
      )
    }
    return t(
      'After enabling, client request headers are forwarded to the upstream, excluding standard authentication headers, cookies and transport headers:'
    )
  })()
  const effects = (() => {
    if (isRequest) {
      return [
        t(
          'Model redirect, parameter override and system prompt are unavailable'
        ),
        t(
          'Format conversion is unavailable; the client must use a format the upstream supports'
        ),
        t(
          'Client information such as User-Agent and IP may be exposed to the upstream'
        ),
        t(
          'Standard authentication headers, cookies and transport headers remain excluded'
        ),
      ]
    }
    if (isBody) {
      return [
        t('Model redirect is unavailable'),
        t('Parameter override and system prompt are unavailable'),
        t(
          'Format conversion is unavailable; the client must use a format the upstream supports'
        ),
      ]
    }
    return [
      t(
        'Client information such as User-Agent and IP is exposed to the upstream'
      ),
      t(
        'Client headers override the gateway defaults and may cause upstream errors'
      ),
      t('Entries configured in Request Header Override still take priority'),
    ]
  })()

  return (
    <ConfirmDialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={
        <span className='text-destructive flex items-center gap-2'>
          <AlertTriangle className='size-5 shrink-0' aria-hidden='true' />
          {title}
        </span>
      }
      desc={
        <div className='space-y-3 text-sm'>
          <p>{useCase}</p>
          <p>{intro}</p>
          <ul className='list-disc space-y-1 pl-5'>
            {effects.map((item) => (
              <li key={item}>{item}</li>
            ))}
          </ul>
          {isBody && props.channelType === CHANNEL_TYPE_ADVANCED_CUSTOM && (
            <p>
              {t(
                'Channel-level body passthrough applies to all routes. Requests to routes that require format conversion will fail. To enable passthrough for selected routes only, use the route-level switches instead.'
              )}
            </p>
          )}
          <p className='text-foreground font-medium'>
            {t('Make sure you understand these effects before enabling.')}
          </p>
        </div>
      }
      confirmText={t('Enable passthrough')}
      destructive
      handleConfirm={props.handleConfirm}
    />
  )
}
