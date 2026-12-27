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
import { lazy, Suspense } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { LoadingState } from '@/components/loading-state'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { partnerManagementAccess } from './partners/permissions'

const InvoiceDetail = lazy(async () => ({
  default: (await import('./invoice/admin/detail-dialog')).DetailDialog,
}))
const PartnerDetail = lazy(async () => ({
  default: (await import('./partners/application-detail-dialog'))
    .PartnerApplicationDetailDialog,
}))

type ReviewProps = { id: number; onClose: () => void }

function PendingReview(props: Pick<ReviewProps, 'onClose'>) {
  const { t } = useTranslation()
  return (
    <Dialog
      open
      title={t('Loading...')}
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
    >
      <LoadingState />
    </Dialog>
  )
}

export function InvoiceReview(props: ReviewProps) {
  const user = useAuthStore((state) => state.auth.user)
  return !user || user.role !== ROLE.SUPER_ADMIN ? null : (
    <Suspense fallback={<PendingReview onClose={props.onClose} />}>
      <InvoiceDetail
        id={props.id}
        reviewer={user.id}
        onClose={props.onClose}
        onSaved={props.onClose}
      />
    </Suspense>
  )
}

export function PartnerReview(props: ReviewProps) {
  const user = useAuthStore((state) => state.auth.user)
  return user && partnerManagementAccess(user).reviewApplications ? (
    <Suspense fallback={<PendingReview onClose={props.onClose} />}>
      <PartnerDetail
        id={props.id}
        reviewer={user.id}
        canReview={partnerManagementAccess(user).reviewApplications}
        onClose={props.onClose}
      />
    </Suspense>
  ) : null
}
