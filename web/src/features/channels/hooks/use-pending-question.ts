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
import { useCallback, useEffect, useRef, useState } from 'react'

/**
 * Lets an async handler wait for the answer to a dialog. `fallback` answers
 * the question when the component goes away first.
 */
export function usePendingQuestion<Details, Answer>(fallback: Answer) {
  const [question, setQuestion] = useState<{
    open: boolean
    details: Details | null
  }>({ open: false, details: null })
  const resolver = useRef<((answer: Answer) => void) | null>(null)

  const answer = useCallback((value: Answer) => {
    // The details stay so the dialog keeps its text while it closes.
    setQuestion((previous) => ({ ...previous, open: false }))
    resolver.current?.(value)
    resolver.current = null
  }, [])

  const ask = useCallback(
    (details: Details) =>
      new Promise<Answer>((resolve) => {
        resolver.current = resolve
        setQuestion({ open: true, details })
      }),
    []
  )

  useEffect(
    () => () => {
      resolver.current?.(fallback)
      resolver.current = null
    },
    [fallback]
  )

  return { ...question, ask, answer }
}
