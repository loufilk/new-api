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
import { createFileRoute, useLocation } from '@tanstack/react-router'
import { z } from 'zod'

import { CanvasLink } from '@/features/canvas-link'

// Search validation keeps typed router links supported. Consent reads the raw
// search string below because state is opaque, including numeric-looking values.
const canvasLinkSearchSchema = z.object({
  redirect_uri: z.string().optional().catch(undefined),
  state: z.string().optional().catch(undefined),
})

export const Route = createFileRoute('/_authenticated/canvas-link')({
  validateSearch: canvasLinkSearchSchema,
  component: CanvasLinkRoute,
})

function CanvasLinkRoute() {
  const searchStr = useLocation({ select: (location) => location.searchStr })
  const search = new URLSearchParams(searchStr)
  return (
    <CanvasLink
      redirectUri={
        search.getAll('redirect_uri').length === 1
          ? search.get('redirect_uri')
          : null
      }
      state={search.getAll('state').length === 1 ? search.get('state') : null}
    />
  )
}
