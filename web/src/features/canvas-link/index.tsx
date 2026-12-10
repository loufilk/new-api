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
import { useMutation, useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { ArrowRight, Loader2, Palette } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { toIntlLocale } from '@/i18n/languages'
import { isHttpUrl } from '@/lib/content-format'
import { formatNumber } from '@/lib/format'
import {
  getServerErrorSources,
  getServerErrorStatus,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { authorizeCanvasLink, classifyCanvasLinkFailure } from './api'
import { canvasLinkConfigOptions } from './hooks/use-canvas-site-url'

type CanvasLinkProps = {
  redirectUri: string | null
  state: string | null
}

export function CanvasLink(props: CanvasLinkProps) {
  const user = useAuthStore((state) => state.auth.user)
  return (
    <CanvasConsent
      key={`${user?.id}:${props.redirectUri}:${props.state}`}
      {...props}
    />
  )
}

function CanvasConsent(props: CanvasLinkProps) {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  const config = useQuery(canvasLinkConfigOptions(user?.id))
  const authorization = useMutation({
    mutationFn: authorizeCanvasLink,
    retry: false,
    gcTime: 0,
    meta: { errorToast: false, redirectOnInternalServerError: false },
  })

  useEffect(() => {
    if (!authorization.data || !props.redirectUri || !props.state) return
    const target = authorization.data.redirect_to
    if (!isHttpUrl(target)) return
    const destination = new URL(target)
    const callback = new URL(props.redirectUri)
    if (
      destination.origin !== callback.origin ||
      destination.pathname !== callback.pathname ||
      destination.searchParams.get('state') !== props.state
    ) {
      return
    }
    window.location.replace(target)
  }, [authorization.data, props.redirectUri, props.state])

  if (config.isPending) return <LoadingState />
  if (config.isError || !config.data) {
    return (
      <ErrorState
        title={t('Could not load Canvas Studio')}
        onRetry={() => void config.refetch()}
      />
    )
  }
  if (!config.data.enabled || !isHttpUrl(config.data.site_url)) {
    return <ErrorState title={t('Canvas Studio is not available yet')} />
  }
  if (!config.data.allowed) {
    return (
      <ErrorState title={t('Canvas Studio is not enabled for your account')} />
    )
  }

  const siteUrl = config.data.site_url
  const requestValid = Boolean(
    props.redirectUri && isHttpUrl(props.redirectUri) && props.state
  )
  if (!requestValid) {
    return (
      <ErrorState
        icon={Palette}
        title={t('Start from Canvas Studio')}
        description={t(
          'Open Canvas Studio and choose to sign in with your existing account.'
        )}
        action={
          <Button render={<a href={siteUrl} rel='noreferrer' />}>
            {t('Open Canvas Studio')}
            <ArrowRight />
          </Button>
        }
      />
    )
  }

  const failure = classifyCanvasLinkFailure(authorization.error)
  const failureMessages = {
    disabled: 'Canvas Studio is not available yet',
    not_allowed: 'Canvas Studio is not enabled for your account',
    invalid_request:
      'This authorization request has expired. Start again from Canvas Studio.',
    rate_limited: 'Please wait before trying again.',
    unknown: 'Could not authorize Canvas Studio. Please try again.',
  } as const
  const sessionExpired = getServerErrorStatus(authorization.error) === 401
  const terminalFailure =
    sessionExpired ||
    (authorization.isError &&
      ['disabled', 'not_allowed', 'invalid_request'].includes(failure))
  const authorize = () => {
    if (props.redirectUri && props.state) {
      authorization.mutate({
        redirect_uri: props.redirectUri,
        state: props.state,
      })
    }
  }

  return (
    <div className='mx-auto flex w-full max-w-xl flex-1 items-center px-4 py-8 sm:px-6'>
      <Card className='w-full min-w-0'>
        <CardHeader>
          <Palette className='text-primary mb-2 size-8' aria-hidden='true' />
          <CardTitle>{t('Authorize Canvas Studio')}</CardTitle>
          <CardDescription>
            {t('Use your existing account and wallet in Canvas Studio.')}
          </CardDescription>
        </CardHeader>
        <CardContent className='space-y-5'>
          <dl className='bg-muted/40 grid gap-4 rounded-lg p-4 text-sm'>
            <div>
              <dt className='text-muted-foreground'>{t('Account')}</dt>
              <dd className='mt-1 font-medium break-all'>{user?.username}</dd>
            </div>
            <div>
              <dt className='text-muted-foreground'>{t('Canvas website')}</dt>
              <dd className='mt-1 font-medium break-all'>
                {new URL(siteUrl).origin}
              </dd>
            </div>
          </dl>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Canvas Studio can make API requests using your account balance with its dedicated API keys, including a text-model key when enabled. You can revoke them from API Keys.'
            )}
          </p>
          {authorization.isError && (
            <Alert variant='destructive'>
              <AlertDescription>
                {sessionExpired
                  ? t(
                      'Your sign-in session has expired. Sign in again to continue.'
                    )
                  : t(failureMessages[failure])}
              </AlertDescription>
            </Alert>
          )}
          {authorization.isSuccess && (
            <LoadingState inline message={t('Opening Canvas Studio...')} />
          )}
        </CardContent>
        <CardFooter className='flex flex-wrap gap-2'>
          {terminalFailure ? (
            <Button render={<a href={siteUrl} rel='noreferrer' />}>
              {t('Return to Canvas Studio')}
            </Button>
          ) : (
            <CanvasAuthorizeButton
              key={authorization.failureCount}
              error={authorization.error}
              busy={authorization.isPending || authorization.isSuccess}
              onAuthorize={authorize}
            />
          )}
          <Button
            variant='outline'
            disabled={authorization.isPending}
            render={<Link to='/dashboard' />}
          >
            {t('Cancel')}
          </Button>
        </CardFooter>
      </Card>
    </div>
  )
}

function CanvasAuthorizeButton(props: {
  error: unknown
  busy: boolean
  onAuthorize: () => void
}) {
  const { t, i18n } = useTranslation()
  const [remaining, setRemaining] = useState(() => {
    if (getServerErrorStatus(props.error) !== 429) return 0
    for (const source of getServerErrorSources(props.error)) {
      const response = source.response as
        | { headers?: Record<string, unknown> }
        | undefined
      const value = response?.headers?.['retry-after']
      if (typeof value !== 'string' && typeof value !== 'number') continue
      const seconds = Number(value)
      if (Number.isFinite(seconds) && seconds >= 0) return Math.ceil(seconds)
      const until = Date.parse(String(value))
      if (Number.isFinite(until)) {
        return Math.max(0, Math.ceil((until - Date.now()) / 1000))
      }
    }
    return 30
  })
  useEffect(() => {
    if (remaining <= 0) return
    const timer = window.setTimeout(
      () => setRemaining((value) => Math.max(0, value - 1)),
      1000
    )
    return () => window.clearTimeout(timer)
  }, [remaining])

  return (
    <Button onClick={props.onAuthorize} disabled={props.busy || remaining > 0}>
      {props.busy && <Loader2 className='animate-spin' />}
      {remaining > 0
        ? t('Retry in {{seconds}} seconds', {
            seconds: formatNumber(
              remaining,
              toIntlLocale(i18n.resolvedLanguage || i18n.language)
            ),
          })
        : t('Authorize and continue')}
      {!props.busy && remaining === 0 && <ArrowRight />}
    </Button>
  )
}
