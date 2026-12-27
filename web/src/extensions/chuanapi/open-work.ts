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
import { formatMinorMoney } from '@/features/agent-platform/lib/money'
import { formatTimestamp } from '@/lib/format'
import { ROLE } from '@/lib/roles'
import type { AuthUser } from '@/stores/auth-store'

import type { OpenWorkSource } from '../console-tools'
import { listInvoices, reviewKey } from './invoice/admin/api'
import { InvoiceReview, PartnerReview } from './open-work-reviews'
import { listPartnerApplications, partnerKey } from './partners/api'
import { partnerManagementAccess } from './partners/permissions'

const invoices = (user: AuthUser): OpenWorkSource => ({
  key: 'invoices',
  countKey: 'invoices',
  queryKey: [...reviewKey, user.id, 'open-work'],
  load: async (signal, locale) => {
    // Includes applications somebody has claimed and not finished yet.
    const page = await listInvoices(1, 'pending', signal)
    return {
      total: page.total,
      entries: page.items.map((invoice) => ({
        id: invoice.id,
        title: `#${invoice.id} · ${formatMinorMoney(
          invoice.amount_minor,
          invoice.currency,
          2,
          locale
        )}`,
        detail: formatTimestamp(invoice.created_at),
      })),
    }
  },
  label: '{{count}} invoice applications are waiting for review',
  page: '/invoice-management',
  Review: InvoiceReview,
})

const partnerApplications = (user: AuthUser): OpenWorkSource => ({
  key: 'partner-applications',
  countKey: 'partner_applications',
  queryKey: [...partnerKey, 'admin', user.id, 'open-work'],
  load: async (signal) => {
    const pages = await Promise.all(
      (['submitted', 'reviewing'] as const).map((status) =>
        listPartnerApplications({ admin: true, page: 1, status, signal })
      )
    )
    return {
      total: pages.reduce((total, page) => total + page.total, 0),
      entries: pages
        .flatMap((page) => page.items)
        .map((application) => ({
          id: application.id,
          title: `#${application.id} · ${application.site_name}`,
          detail: formatTimestamp(application.created_at),
        })),
    }
  },
  label: '{{count}} partner applications are waiting for review',
  page: '/partner-application-management',
  Review: PartnerReview,
})

/** The applications this administrator may decide on. */
export default function openWork(user: AuthUser): OpenWorkSource[] {
  return [
    ...(user.role === ROLE.SUPER_ADMIN ? [invoices(user)] : []),
    ...(partnerManagementAccess(user).reviewApplications
      ? [partnerApplications(user)]
      : []),
  ]
}
