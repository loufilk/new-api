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
import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'

import { CanvasLink } from '@/features/canvas-link'

// The router JSON-decodes query values, so a state such as `123…` arrives as a
// number that may already have lost digits. Only strings are accepted; any
// other value is dropped and the page reports an invalid link instead of
// forwarding an altered state.
const canvasLinkSearchSchema = z.object({
  redirect_uri: z.string().optional().catch(undefined),
  state: z.string().optional().catch(undefined),
})

export const Route = createFileRoute('/_authenticated/canvas-link')({
  validateSearch: canvasLinkSearchSchema,
  component: CanvasLinkRoute,
})

function CanvasLinkRoute() {
  const search = Route.useSearch()
  return (
    <CanvasLink
      redirectUri={search.redirect_uri ?? null}
      state={search.state ?? null}
    />
  )
}
