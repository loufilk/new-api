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
import { useCallback, useState, type SetStateAction } from 'react'

/** Keep a payment-method list or a store/product pair as a single edit.
 * A server refresh replaces an untouched value, but undo always uses the
 * latest server value. A slow acknowledgement cannot erase a newer edit.
 */
export function usePaymentDraft<T extends object>(source: T) {
  const incoming = JSON.stringify(source)
  const [draft, setDraft] = useState({ incoming, saved: source, value: source })
  const changed = JSON.stringify(draft.value) !== JSON.stringify(draft.saved)
  if (draft.incoming !== incoming) {
    setDraft({ incoming, saved: source, value: changed ? draft.value : source })
  }
  const change = useCallback((update: SetStateAction<T>) => {
    setDraft((prev) => ({
      ...prev,
      value: typeof update === 'function' ? update(prev.value) : update,
    }))
  }, [])
  function acknowledge(saved: T) {
    const submitted = draft.value
    setDraft((prev) => ({
      ...prev,
      saved,
      value: prev.value === submitted ? saved : prev.value,
    }))
  }
  function discard() {
    setDraft((prev) => ({ ...prev, value: prev.saved }))
  }
  return {
    value: draft.value,
    saved: draft.saved,
    changed,
    change,
    acknowledge,
    discard,
  }
}
