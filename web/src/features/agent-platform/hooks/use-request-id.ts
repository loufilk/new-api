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
import { useState } from 'react'

/** A transport retry must retain its business identity until the payload changes. */
export function useRequestId() {
  const [identify] = useState(() => {
    let current: { signature: string; id: string } | null = null
    const requestId = (payload: unknown): string => {
      const signature = JSON.stringify(payload)
      if (current?.signature !== signature) {
        current = { signature, id: crypto.randomUUID() }
      }
      return current.id
    }
    requestId.reset = () => {
      current = null
    }
    return requestId
  })
  return identify
}
