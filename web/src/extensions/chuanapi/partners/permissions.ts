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
import { hasPermission } from '@/lib/admin-permissions'
import { ROLE } from '@/lib/roles'
import type { AuthUser } from '@/stores/auth-store'

// Match the server's admin-role gate before checking the delegated grants.
// Updating settings requires a readable revision in this editor, and the
// review endpoint itself requires both read and review on applications.
export function partnerManagementAccess(user?: AuthUser | null) {
  const admin = (user?.role ?? ROLE.GUEST) >= ROLE.ADMIN
  const readApplications =
    admin && hasPermission(user, 'partner_applications', 'read')
  const readSettings = admin && hasPermission(user, 'partner_settings', 'read')
  return {
    open: readApplications || readSettings,
    readApplications,
    readSettings,
    reviewApplications:
      readApplications && hasPermission(user, 'partner_applications', 'review'),
    editSettings:
      readSettings && hasPermission(user, 'partner_settings', 'update'),
  }
}
