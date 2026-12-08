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
import { useTranslation } from 'react-i18next'

import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { Badge } from '@/components/ui/badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { BillingModeStatus } from './mode-api'

type Accounts = NonNullable<BillingModeStatus['accounts']>

export function BillingModeAccounts(props: { accounts: Accounts }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const reasons: Record<string, string> = {
    retained_strict_responsibilities: t(
      'Retained strict billing must be closed before switching back.'
    ),
    active_requests: t('Requests are still running'),
    speed_settlement_pending: t('Speed billing settlement is pending'),
    request_outcome_unknown: t('Request outcome needs review'),
    strict_finalization_pending: t('Strict billing finalization is pending'),
    task_settlement_pending: t('Task settlement is pending'),
    legacy_task_review: t('A historical task needs review'),
    orphan_task_owner: t('Task billing ownership needs review'),
    midjourney_settlement_pending: t('Midjourney settlement is pending'),
    speed_task_receipt_pending: t('Task billing receipt is pending'),
    speed_midjourney_receipt_pending: t(
      'Midjourney billing receipt is pending'
    ),
    speed_receipt_identity_mismatch: t(
      'Billing receipt does not match the pending settlement'
    ),
    funded_lane_obligations: t('Funded account obligations remain'),
    untracked_speed_hold: t('An unmatched billing hold needs review'),
    publication_pending: t('Account mode update is being published'),
    waiting_for_controller: t('Waiting for account mode update'),
    redis_unavailable: t('Shared account state is unavailable'),
    redis_continuity_lost: t('Shared account state continuity needs review'),
    gate_state_missing: t('Account admission state is missing'),
    gate_identity_changed: t('Account admission identity needs review'),
    gate_state_corrupt: t('Account admission state needs repair'),
    gate_generation_changed: t('Account mode changed during transition'),
  }
  const explanations: Record<string, string> = {
    admission_gate_not_ready: t(
      'Account admission is not ready for mode changes.'
    ),
    redis_continuity_unavailable: t(
      'The shared account state needs reconciliation before mode changes.'
    ),
    account_reconciliation_required: t(
      'Accounts needing reconciliation keep their current mode while other accounts can switch.'
    ),
    accounts_waiting_for_existing_work: t(
      'Accounts with unfinished billing keep their current mode until that work is settled.'
    ),
  }
  const modeLabels = {
    strict: t('Strict mode'),
    speed_first: t('Speed-first mode'),
  }
  const counts = [
    [t('Accounts in strict mode'), props.accounts.strict],
    [t('Accounts in speed-first mode'), props.accounts.speed_first],
    [t('Accounts waiting to switch'), props.accounts.waiting],
    [t('Accounts needing attention'), props.accounts.blocked],
  ] as const
  const columns: StaticDataTableColumn<
    NonNullable<Accounts['accounts']>[number]
  >[] = [
    {
      id: 'account',
      header: t('User ID'),
      cell: (row) => formatNumber(row.user_id, locale),
    },
    {
      id: 'current',
      header: t('Current billing mode'),
      cell: (row) => modeLabels[row.effective_mode],
    },
    {
      id: 'target',
      header: t('Target billing mode'),
      cell: (row) => modeLabels[row.target_mode],
    },
    {
      id: 'reason',
      header: t('Reason'),
      cell: (row) => (
        <p className='max-w-xs whitespace-normal'>
          {reasons[row.blocker] ?? t('Account state needs review')}
        </p>
      ),
    },
    {
      id: 'work',
      header: t('Outstanding billing'),
      cell: (row) => (
        <p className='max-w-xs whitespace-normal'>
          {t(
            '{{running}} running · {{pending}} awaiting settlement · {{unknown}} to review',
            {
              running: formatNumber(row.active_requests, locale),
              pending: formatNumber(row.pending_events, locale),
              unknown: formatNumber(row.unknown_requests, locale),
            }
          )}
        </p>
      ),
    },
  ]
  return (
    <div className='min-w-0 space-y-3'>
      <dl className='grid grid-cols-2 gap-3 text-sm sm:grid-cols-4'>
        {counts.map(([label, count]) => (
          <div key={label} className='min-w-0'>
            <dt className='text-muted-foreground'>{label}</dt>
            <dd className='font-medium tabular-nums'>
              {formatNumber(count, locale)}
            </dd>
          </div>
        ))}
      </dl>
      {props.accounts.reason && explanations[props.accounts.reason] && (
        <p className='text-muted-foreground text-sm'>
          {explanations[props.accounts.reason]}
        </p>
      )}
      {Object.keys(props.accounts.reasons ?? {}).length > 0 && (
        <div className='flex flex-wrap gap-2'>
          {Object.entries(props.accounts.reasons ?? {}).map(
            ([reason, count]) => (
              <Badge
                key={reason}
                variant='outline'
                className='h-auto whitespace-normal'
              >
                {reasons[reason] ?? t('Account state needs review')}:{' '}
                {formatNumber(count, locale)}
              </Badge>
            )
          )}
        </div>
      )}
      {props.accounts.accounts && props.accounts.accounts.length > 0 && (
        <div className='min-w-0 space-y-2'>
          <h3 className='text-sm font-medium'>
            {t('Accounts awaiting a mode change')}
          </h3>
          <StaticDataTable
            columns={columns}
            data={props.accounts.accounts}
            getRowKey={(row) => row.user_id}
          />
          <p className='text-muted-foreground text-xs'>
            {t('Showing up to 20 accounts that are waiting or need attention.')}
          </p>
        </div>
      )}
    </div>
  )
}
