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
import { useCallback, useId, useLayoutEffect, useRef, useState } from 'react'

// Tokens are opaque to callers; only the current committed dialog session may
// apply an asynchronous result or invoke a completion callback.
export type DialogRequestOwner = object

export function useDialogRequestOwner(
  open: boolean,
  sourceId: string | number | null | undefined
) {
  const scope = useId()
  const [source, setSource] = useState({ open, sourceId, generation: 0 })
  if (source.open !== open || source.sourceId !== sourceId) {
    setSource({ open, sourceId, generation: source.generation + 1 })
  }
  const ownerRef = useRef<{ active: boolean } | null>(null)
  useLayoutEffect(() => {
    const owner = { active: open }
    ownerRef.current = owner
    return () => {
      owner.active = false
      if (ownerRef.current === owner) ownerRef.current = null
    }
  }, [open, sourceId, source.generation])

  const captureOwner = useCallback((): DialogRequestOwner | null => {
    const owner = ownerRef.current
    return owner?.active ? owner : null
  }, [])
  const isCurrent = useCallback((owner: DialogRequestOwner | null): boolean => {
    const current = ownerRef.current
    return current !== null && current.active && current === owner
  }, [])
  const invalidate = useCallback(() => {
    if (ownerRef.current) ownerRef.current.active = false
  }, [])

  return {
    scope,
    generation: source.generation,
    captureOwner,
    isCurrent,
    invalidate,
  }
}
