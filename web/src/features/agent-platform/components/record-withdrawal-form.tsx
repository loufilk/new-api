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
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { useRequestId } from '../hooks/use-request-id'
import { parseAgentQuota } from '../lib/money'
import { recordSimpleWithdrawal } from '../simple-root-api'
import { ActionForm, type ActionField } from './action-form'

const amount = (name: string, label: string): ActionField => ({
  name,
  label,
  kind: 'text',
  validate: (value) =>
    (parseAgentQuota(String(value)) ?? -1) >= 0
      ? undefined
      : 'Enter a valid amount',
})

/** Records a payout that support has already made by hand. */
export function RecordWithdrawalForm(props: {
  /** Leave out to ask for the user. */
  userId?: number
  ticketId?: number
  /** Where the payout was agreed, such as a ticket. */
  evidence?: string
  onClose: () => void
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const requestId = useRequestId()
  return (
    <ActionForm
      title={
        props.userId === undefined
          ? t('Record withdrawal')
          : t('Record withdrawal for user #{{id}}', { id: props.userId })
      }
      fields={[
        ...(props.userId === undefined
          ? [
              {
                name: 'user_id',
                label: 'User ID',
                kind: 'integer' as const,
                min: 1,
              },
            ]
          : []),
        amount('referral', 'Referral reward ($)'),
        amount('payment', 'Payment-code profit ($)'),
        { name: 'reason', label: 'Reason', kind: 'textarea', max: 255 },
        {
          name: 'evidence',
          label: 'Support evidence',
          kind: 'textarea',
          max: 255,
        },
        {
          name: 'confirmed',
          label:
            'I confirm the manual payment is complete. Record it and deduct the balance.',
          kind: 'checkbox',
          mustBeTrue: true,
        },
      ]}
      initial={props.evidence ? { evidence: props.evidence } : {}}
      onClose={props.onClose}
      onSubmit={async (values) => {
        const quota = (name: string) =>
          parseAgentQuota(String(values[name] ?? '0')) ?? Number.NaN
        await recordSimpleWithdrawal({
          request_id: props.ticketId
            ? `support-withdrawal:${props.ticketId}`
            : requestId(values),
          ...(props.ticketId
            ? {
                ticket_id: props.ticketId,
                manual_payment_confirmed: values.confirmed === true,
              }
            : {}),
          user_id: props.userId ?? Number(values.user_id),
          referral_quota: quota('referral'),
          payment_quota: quota('payment'),
          reason: String(values.reason),
          evidence: String(values.evidence),
        })
        toast.success(t('Withdrawal recorded'))
        await Promise.all([
          client.invalidateQueries({ queryKey: ['simple-root'] }),
          client.invalidateQueries({ queryKey: ['agent-platform'] }),
          ...(props.ticketId
            ? [
                client.invalidateQueries({
                  queryKey: ['dashboard', 'admin-overview'],
                }),
                client.invalidateQueries({ queryKey: ['support-tickets'] }),
                client.invalidateQueries({ queryKey: ['support-ticket'] }),
              ]
            : []),
        ])
        props.onClose()
      }}
      submitLabel={t('Save')}
    />
  )
}
