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
import { useMutation } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { toIntlLocale } from '@/i18n/languages'
import { isHttpUrl } from '@/lib/content-format'
import { formatNumber } from '@/lib/format'

import {
  authorizeCanvasLink,
  type CanvasLinkFailure,
  classifyCanvasLinkFailure,
} from './api'

type CanvasLinkProps = {
  redirectUri: string | null
  state: string | null
}

type CanvasRateLimitProps = {
  error: unknown
  onRetry: () => void
}

function CanvasRateLimit(props: CanvasRateLimitProps) {
  const { t, i18n } = useTranslation()
  const [wait] = useState(() => {
    const header =
      isAxiosError(props.error) && props.error.response?.headers['retry-after']
    const value = String(header ?? '').trim()
    if (/^\d+$/.test(value)) return Number(value)
    if (!/GMT$/i.test(value)) return 0
    const date = Date.parse(value)
    return Number.isFinite(date)
      ? Math.max(0, Math.ceil((date - Date.now()) / 1000))
      : 0
  })
  const [deadline] = useState(() => performance.now() + wait * 1000)
  const restart = deadline > (600 - 30) * 1000
  const [remaining, setRemaining] = useState(wait)
  useEffect(() => {
    if (!wait) return
    const timer = window.setInterval(() => {
      const left = Math.max(0, Math.ceil((deadline - performance.now()) / 1000))
      setRemaining(left)
      if (!left) window.clearInterval(timer)
    }, 1000)
    return () => window.clearInterval(timer)
  }, [deadline, wait])
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const duration = `${formatNumber(Math.floor(remaining / 60), locale)}:${formatNumber(remaining % 60, locale).padStart(2, '0')}`
  let description: string | undefined
  if (restart && !remaining) {
    description = t('Restart sign-in from the canvas site.')
  } else if (restart) {
    description = t(
      'Wait {{duration}}, then restart sign-in from the canvas site.',
      { duration }
    )
  } else if (remaining) {
    description = t('Retry will be available in {{duration}}.', {
      duration,
    })
  } else if (!wait) {
    description = t('Please wait a few minutes and try again.')
  }
  return (
    <ErrorState
      title={t('Too many canvas sign-in attempts')}
      description={description}
      onRetry={!restart && !remaining ? props.onRetry : undefined}
    />
  )
}

/**
 * Completes a sign-in started by the canvas: authorizes the requested
 * callback and leaves for it. A link without both values is invalid.
 */
export function CanvasLink(props: CanvasLinkProps) {
  const { t } = useTranslation()
  const request = useMemo(
    () =>
      props.redirectUri && props.state
        ? { redirect_uri: props.redirectUri, state: props.state }
        : null,
    [props.redirectUri, props.state]
  )

  const authorize = useMutation({
    mutationFn: authorizeCanvasLink,
    meta: { errorToast: false },
  })

  // Issue one authorization code per page visit, including under StrictMode.
  const authorizeStarted = useRef(false)
  const [attempt, setAttempt] = useState(0)
  const authorizeMutate = authorize.mutate
  useEffect(() => {
    if (!request || authorizeStarted.current) return
    authorizeStarted.current = true
    authorizeMutate(request)
  }, [authorizeMutate, request])

  const target = authorize.data?.redirect_to
  const canEnter = target !== undefined && isHttpUrl(target)
  useEffect(() => {
    if (canEnter && target) window.location.replace(target)
  }, [canEnter, target])

  let failure: CanvasLinkFailure | null = null
  if (!request) {
    failure = 'invalid_request'
  } else if (authorize.isError) {
    failure = classifyCanvasLinkFailure(authorize.error)
  } else if (target !== undefined && !canEnter) {
    failure = 'unknown'
  }

  if (failure === null) {
    return <LoadingState className='h-full' message={t('Entering canvas...')} />
  }

  const retry = () => {
    if (!request) return
    setAttempt((previous) => previous + 1)
    authorize.reset()
    authorizeMutate(request)
  }

  switch (failure) {
    case 'not_allowed':
      return (
        <ErrorState
          title={t('Canvas is not available for your account')}
          description={t(
            'Your account is not in a group that can use the canvas. Contact your administrator to request access.'
          )}
        />
      )
    case 'disabled':
      return (
        <ErrorState
          title={t('Canvas is not enabled')}
          description={t('The canvas has not been enabled on this site.')}
        />
      )
    case 'invalid_request':
      return (
        <ErrorState
          title={t('Invalid canvas link')}
          description={t(
            'This canvas sign-in link is invalid or has expired. Return to the canvas and try again.'
          )}
        />
      )
    case 'rate_limited':
      return (
        <CanvasRateLimit
          key={attempt}
          error={authorize.error}
          onRetry={retry}
        />
      )
    default:
      return (
        <ErrorState
          title={t('Could not open the canvas')}
          description={t(
            'Something went wrong while connecting to the canvas. Please try again.'
          )}
          onRetry={retry}
        />
      )
  }
}
