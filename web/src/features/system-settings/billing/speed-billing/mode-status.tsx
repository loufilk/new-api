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
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { BillingModeAccounts } from './mode-accounts'
import type { BillingModeStatus } from './mode-api'

export function BillingModeProgress(props: { status: BillingModeStatus }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const status = props.status
  const modeLabels: Record<string, string> = {
    strict: t('Strict mode'),
    speed_first: t('Speed-first mode'),
  }
  const stateLabels = {
    ready: t('Billing mode applied'),
    pending: t('Billing mode transition pending'),
    blocked: t('Billing mode needs attention'),
    disabled: t('Billing mode switching unavailable'),
  }
  const columns: StaticDataTableColumn<BillingModeStatus['nodes'][number]>[] = [
    {
      id: 'node',
      header: t('Node'),
      cell: (row) => <span className='break-all'>{row.node_name}</span>,
    },
    {
      id: 'role',
      header: t('Role'),
      cell: (row) => row.process_role || t('Unknown'),
    },
    {
      id: 'target',
      header: t('Received target'),
      cell: (row) => modeLabels[row.applied_mode] ?? t('Unknown'),
    },
    {
      id: 'status',
      header: t('Status'),
      cell: (row) => {
        let label = row.ready ? t('Target received') : t('Waiting for node')
        if (!row.online) {
          label = t('Offline')
        }
        return (
          <div className='space-y-1'>
            <Badge variant={row.online && row.ready ? 'secondary' : 'outline'}>
              {label}
            </Badge>
            {row.reason && (
              <p className='text-muted-foreground max-w-sm text-xs break-words'>
                {t(row.reason)}
              </p>
            )}
          </div>
        )
      },
    },
  ]
  return (
    <div className='min-w-0 space-y-3' aria-live='polite'>
      <div className='flex flex-wrap items-center gap-2'>
        <Badge variant={status.ready ? 'secondary' : 'outline'}>
          {stateLabels[status.state]}
        </Badge>
        <span className='text-muted-foreground text-xs'>
          {t('Configuration revision: {{revision}}', {
            revision: formatNumber(status.revision, locale),
          })}
        </span>
      </div>
      {status.reason && (
        <Alert>
          <AlertDescription>{t(status.reason)}</AlertDescription>
        </Alert>
      )}
      {status.retain_strict_responsibilities &&
        status.accounts?.retained_accounts !== undefined && (
          <Alert>
            <AlertDescription>
              {t('Old strict billing awaiting closure: {{accounts}} accounts', {
                accounts: formatNumber(
                  status.accounts.retained_accounts,
                  locale
                ),
              })}
            </AlertDescription>
          </Alert>
        )}
      {status.accounts && <BillingModeAccounts accounts={status.accounts} />}
      <StaticDataTable
        columns={columns}
        data={status.nodes}
        getRowKey={(row) => row.node_name}
        emptyContent={t('No node acknowledgments are available.')}
      />
    </div>
  )
}
