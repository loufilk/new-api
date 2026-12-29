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
import type { ReactNode } from 'react'

import { useAuthStore } from '@/stores/auth-store'

interface ModelPageLinkProps {
  name: string
  /** Opens the details on the current page. */
  onOpen?: (modelName: string) => void
  className?: string
  /** What signed-in customers see instead of the link. */
  children: ReactNode
}

/**
 * A real link to the page of a model, so search engines and new tabs can reach
 * it. Only visitors get one: the list of a signed-in customer can hold private
 * models, and those names must not get into addresses.
 */
export function ModelPageLink(props: ModelPageLinkProps) {
  const signedIn = useAuthStore((state) => Boolean(state.auth.user))
  if (signedIn) return props.children

  return (
    <a
      href={`/pricing/${encodeURIComponent(props.name)}`}
      title={props.name}
      className={props.className}
      onClick={(event) => {
        if (
          !props.onOpen ||
          event.metaKey ||
          event.ctrlKey ||
          event.shiftKey ||
          event.altKey
        ) {
          return
        }
        event.preventDefault()
        props.onOpen(props.name)
      }}
    >
      {props.name}
    </a>
  )
}
