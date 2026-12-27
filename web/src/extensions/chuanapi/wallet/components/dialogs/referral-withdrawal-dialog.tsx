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

import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { WithdrawalContactDialog } from '@/features/agent-platform/components/withdrawal-contact-dialog'

import type { useReferralAccount } from '../../hooks'

/** What can be withdrawn, once the account it belongs to is known. */
export function ReferralWithdrawalDialog(props: {
  account: ReturnType<typeof useReferralAccount>
  referralQuota: number
  onClose: () => void
}) {
  const { t } = useTranslation()
  const { user, isAgent, balance } = props.account
  // An agent also withdraws payment income, so its amount must be known.
  const needed = isAgent && !user.isError ? balance : user
  const income = isAgent ? balance.data : undefined
  if (user.data && needed.data && !needed.isError) {
    return (
      <WithdrawalContactDialog
        userId={user.data.id}
        referralQuota={props.referralQuota}
        paymentQuota={income?.payment_available_quota ?? 0}
        amountDue={income?.amount_due_quota}
        recoveryDebt={income?.payment_debt_quota}
        onClose={props.onClose}
      />
    )
  }
  return (
    <Dialog
      open
      title={t('Contact support to withdraw')}
      onOpenChange={props.onClose}
    >
      {needed.isError ? (
        <ErrorState onRetry={() => void needed.refetch()} />
      ) : (
        <LoadingState />
      )}
    </Dialog>
  )
}
