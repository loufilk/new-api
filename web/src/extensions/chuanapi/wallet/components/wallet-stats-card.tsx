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
import { ChevronRight, Gift } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Card, CardContent } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import type { UserWalletData, WalletSummary } from '../types'

interface WalletStatsCardProps {
  user: UserWalletData | null
  summary: WalletSummary | null
  userLoading?: boolean
  summaryLoading?: boolean
}

const formatAmount = (quota: number, abbreviate = false) =>
  formatQuotaWithCurrency(quota, {
    digitsLarge: 2,
    digitsSmall: 4,
    minimumFractionDigits: 2,
    abbreviate,
  })

/** One balance for everything the customer can spend, and what they used. */
export function WalletStatsCard(props: WalletStatsCardProps) {
  const { t, i18n } = useTranslation()
  const { summary } = props
  const total = summary?.total ?? 0
  const bonus = (summary?.bonus ?? 0) + (summary?.reward ?? 0)
  const testBonus = summary?.agent_test_bonus?.status
  const used = [
    {
      key: 'usage',
      label: t('Total Usage'),
      value: formatAmount(props.user?.used_quota ?? 0, true),
    },
    {
      key: 'requests',
      label: t('API Requests'),
      value: formatNumber(
        props.user?.request_count ?? 0,
        toIntlLocale(i18n.resolvedLanguage || i18n.language)
      ),
    },
  ]

  return (
    <Card data-card-hover='false' className='gap-0 py-0'>
      <CardContent data-wallet-stat='balance' className='p-4 sm:p-5'>
        <h2 className='text-muted-foreground text-sm font-medium'>
          {t('Available balance')}
        </h2>
        {props.summaryLoading ? (
          <>
            <Skeleton className='mt-2 h-9 w-40' />
            <Skeleton className='mt-3 h-4 w-full' />
          </>
        ) : (
          <>
            <p
              className={cn(
                'mt-1 text-3xl font-semibold tracking-tight break-all tabular-nums',
                total < 0 && 'text-destructive'
              )}
            >
              {formatAmount(total)}
            </p>
            {bonus > 0 && (
              <div className='mt-2 space-y-1 text-sm'>
                <p>
                  {t('Includes {{amount}} of bonus credit', {
                    amount: formatAmount(bonus),
                  })}
                </p>
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'Signup bonus applies to eligible models; invitation rewards apply to all models'
                  )}
                </p>
              </div>
            )}
            {testBonus === 'granted' && (
              <p className='text-muted-foreground mt-2 text-xs'>
                {t(
                  'Your $3 agent invitation test credit was added to bonus balance and follows its model restrictions.'
                )}
              </p>
            )}
            {testBonus === 'payment_compliance_required' && (
              <p role='status' className='text-muted-foreground mt-2 text-xs'>
                {t(
                  'Agent invitation test credit was not granted because payment compliance was not confirmed at registration. Contact support for details.'
                )}
              </p>
            )}
          </>
        )}
      </CardContent>
      <dl className='grid grid-cols-2 divide-x border-t'>
        {used.map((item) => (
          <div
            key={item.key}
            data-wallet-stat={item.key}
            className='min-w-0 px-4 py-3 sm:px-5'
          >
            <dt className='text-muted-foreground text-xs'>{item.label}</dt>
            <dd className='mt-1 text-sm font-medium break-all tabular-nums'>
              {props.userLoading ? (
                <Skeleton className='h-5 w-20' />
              ) : (
                item.value
              )}
            </dd>
          </div>
        ))}
      </dl>
      <Link
        to='/affiliate'
        className='hover:bg-muted/50 focus-visible:ring-ring flex min-h-11 items-center gap-2.5 rounded-b-xl border-t px-4 py-2 text-sm outline-none focus-visible:ring-2 focus-visible:ring-inset sm:px-5'
      >
        <Gift className='text-muted-foreground size-4 shrink-0' aria-hidden />
        <span className='min-w-0 flex-1'>
          {t('Invite friends to earn extra rewards')}
        </span>
        <ChevronRight
          className='text-muted-foreground size-4 shrink-0'
          aria-hidden
        />
      </Link>
    </Card>
  )
}
