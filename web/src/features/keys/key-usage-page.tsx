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
import { Link } from '@tanstack/react-router'
import { useState, type FormEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { PublicLayout } from '@/components/layout'
import { PasswordInput } from '@/components/password-input'
import { Button } from '@/components/ui/button'
import { formatQuota, formatTimestampToDate } from '@/lib/format'
import { cn } from '@/lib/utils'

import {
  fetchKeyUsage,
  KeyUsageError,
  normalizeKey,
  type KeyUsage,
  type KeyUsageFailure,
} from './lib/key-usage'

const FAILURES: Record<KeyUsageFailure, string> = {
  rejected:
    'This key did not work. Check that you copied all of it and that it is still enabled.',
  too_many: 'Too many checks in a short time. Wait a few minutes.',
  unavailable: 'Could not load this right now',
}

function Fact(props: { label: string; children: ReactNode }) {
  return (
    <div className='flex items-baseline justify-between gap-4 py-3'>
      <dt className='text-muted-foreground text-sm'>{props.label}</dt>
      <dd className='min-w-0 text-end text-sm font-medium [overflow-wrap:anywhere] tabular-nums'>
        {props.children}
      </dd>
    </div>
  )
}

function UsageResult(props: { usage: KeyUsage }) {
  const { t } = useTranslation()
  const { usage } = props
  const share =
    usage.total_granted > 0
      ? Math.min(
          100,
          Math.max(0, (usage.total_used / usage.total_granted) * 100)
        )
      : 100
  const models = Object.entries(usage.model_limits ?? {})
    .filter(([, allowed]) => allowed)
    .map(([name]) => name)
  return (
    <section
      aria-live='polite'
      className='bg-card shadow-surface rounded-3xl p-6 sm:p-8'
    >
      <h2 className='text-muted-foreground text-sm [overflow-wrap:anywhere]'>
        {usage.name}
      </h2>
      <p className='mt-2 text-[2.5rem] leading-none font-semibold tracking-[-0.035em] tabular-nums'>
        {usage.unlimited_quota
          ? formatQuota(usage.total_used)
          : formatQuota(usage.total_available)}
      </p>
      <p className='text-muted-foreground mt-2 text-sm'>
        {usage.unlimited_quota
          ? t('used so far. This key has no limit of its own.')
          : t('left on this key')}
      </p>
      {!usage.unlimited_quota && (
        <div
          role='img'
          aria-label={t('{{used}} of {{total}} used', {
            used: formatQuota(usage.total_used),
            total: formatQuota(usage.total_granted),
          })}
          className='bg-foreground/8 mt-6 h-2 overflow-hidden rounded-full'
        >
          <div
            className={cn(
              'h-full rounded-full',
              share >= 90 ? 'bg-destructive' : 'bg-primary'
            )}
            style={{ width: `${share}%` }}
          />
        </div>
      )}
      <dl className='divide-border/70 mt-4 divide-y'>
        {!usage.unlimited_quota && (
          <Fact label={t('Used')}>
            {t('{{used}} of {{total}} used', {
              used: formatQuota(usage.total_used),
              total: formatQuota(usage.total_granted),
            })}
          </Fact>
        )}
        {!!usage.daily_quota && usage.daily_used_quota != null && (
          <Fact label={t('Daily limit')}>
            {t('{{used}} of {{total}} used', {
              used: formatQuota(usage.daily_used_quota),
              total: formatQuota(usage.daily_quota),
            })}
            {!!usage.daily_reset_at && (
              <div className='text-muted-foreground text-xs'>
                {t('Resets at {{time}}', {
                  time: new Date(usage.daily_reset_at * 1000).toLocaleString(),
                })}
              </div>
            )}
          </Fact>
        )}
        <Fact label={t('Expires')}>
          {usage.expires_at > 0
            ? formatTimestampToDate(usage.expires_at)
            : t('Never expires')}
        </Fact>
        {usage.model_limits_enabled && (
          <Fact label={t('Models it can use')}>
            {models.length > 0 ? models.join(', ') : t('None')}
          </Fact>
        )}
        {usage.user_quota && (
          <Fact label={t('Account balance')}>
            {formatQuota(usage.user_quota.total_available)}
          </Fact>
        )}
      </dl>
    </section>
  )
}

export function KeyUsagePage() {
  const { t } = useTranslation()
  const [key, setKey] = useState('')
  const [pending, setPending] = useState(false)
  const [usage, setUsage] = useState<KeyUsage | null>(null)
  const [failure, setFailure] = useState<KeyUsageFailure | null>(null)

  async function check(event: FormEvent) {
    event.preventDefault()
    const value = normalizeKey(key)
    if (!value || pending) return
    setPending(true)
    setFailure(null)
    setUsage(null)
    await fetchKeyUsage(value)
      .then(setUsage)
      .catch((error: unknown) =>
        setFailure(
          error instanceof KeyUsageError ? error.reason : 'unavailable'
        )
      )
    setPending(false)
  }

  return (
    <PublicLayout>
      <div className='mx-auto w-full max-w-xl space-y-8 px-4 py-16 sm:py-24'>
        <header className='space-y-3 text-center'>
          <h1 className='text-[2.25rem] leading-tight font-semibold tracking-[-0.035em] sm:text-[2.75rem]'>
            {t('Check a key')}
          </h1>
          <p className='text-muted-foreground mx-auto max-w-md leading-7'>
            {t('See what is left and when it expires. No sign-in needed.')}
          </p>
        </header>
        <form onSubmit={check} className='space-y-3' autoComplete='off'>
          <label htmlFor='key-usage-input' className='sr-only'>
            {t('API Key')}
          </label>
          <div className='flex flex-col gap-3 sm:flex-row'>
            <PasswordInput
              id='key-usage-input'
              className='flex-1 [&_input]:h-12 [&_input]:rounded-2xl [&_input]:px-4 [&_input]:text-base'
              placeholder='sk-…'
              autoComplete='off'
              spellCheck={false}
              value={key}
              onChange={(event) => setKey(event.target.value)}
            />
            <Button
              type='submit'
              className='h-12 rounded-2xl px-6 text-base'
              disabled={pending || !normalizeKey(key)}
            >
              {pending ? t('Checking...') : t('Check')}
            </Button>
          </div>
          <p className='text-muted-foreground text-center text-sm'>
            {t(
              'The key stays in this page. It is not saved and does not appear in the address.'
            )}
          </p>
        </form>
        {failure && (
          <p
            role='alert'
            className='bg-destructive/8 rounded-2xl p-4 text-sm leading-6'
          >
            {t(FAILURES[failure])}
          </p>
        )}
        {usage && <UsageResult usage={usage} />}
        <p className='text-muted-foreground text-center text-sm'>
          {t('Want every request and its cost?')}{' '}
          <Link
            to='/usage-logs'
            className='text-primary font-medium hover:underline'
          >
            {t('Sign in and open Usage Logs')}
          </Link>
        </p>
      </div>
    </PublicLayout>
  )
}
