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
import { redirect } from '@tanstack/react-router'

import { AuthRefreshUnavailable } from '@/lib/auth-refresh-backoff'
import { resolveAuthentication } from '@/lib/auth-session'

import { sanitizeAuthRedirect } from './auth-redirect'

/**
 * `beforeLoad` guard shared by every signed-in layout route.
 *
 * The root guard may have skipped its refresh because no session hint was
 * present. That skip is an optimization for public pages and must not decide
 * a protected route, so resolve against the server before redirecting. An
 * in-memory session returns without a request.
 */
export async function requireAuthenticatedRoute(href: string): Promise<void> {
  const outcome = await resolveAuthentication()
  if (outcome.kind === 'transient_error') {
    // Block child loaders and keep the exact URL until the server can give
    // a verdict. Cached identity (including an expired token) is not enough.
    throw outcome.error instanceof AuthRefreshUnavailable
      ? outcome.error
      : new AuthRefreshUnavailable(Date.now())
  }
  if (outcome.kind !== 'authenticated') {
    throw redirect({
      to: '/sign-in',
      search: {
        redirect:
          sanitizeAuthRedirect(href, window.location.origin) ?? undefined,
      },
      replace: true,
    })
  }
}
