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
import { Check, Copy } from 'lucide-react'
import { type ReactNode, useLayoutEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

type Attempt = {
  owner: symbol
  mark: (id: symbol | null) => void
  timer?: number
  error?: string | number
}

// Only the latest help action may fall back or report a result. Never keep the text.
let active: Attempt | undefined

function cancel() {
  if (!active) return
  window.clearTimeout(active.timer)
  if (active.error != null) toast.dismiss(active.error)
  active = undefined
}

async function write(value: string, attempt: Attempt) {
  const focus = document.activeElement
  try {
    const pending = navigator.clipboard?.writeText(value)
    if (typeof pending?.then === 'function') {
      const result: unknown = await pending
      if (result === undefined || result === true) return true
    }
  } catch {
    // A blocked Clipboard API may still allow a user-initiated legacy copy.
  }
  if (active !== attempt || document.activeElement !== focus) return false
  if (typeof document.execCommand !== 'function') return false

  const field = document.createElement('textarea')
  field.value = value
  field.readOnly = true
  field.tabIndex = -1
  field.style.cssText = 'position:fixed;left:-999999px;top:0'
  const selection = window.getSelection()
  const ranges = selection
    ? Array.from({ length: selection.rangeCount }, (_, i) =>
        selection.getRangeAt(i)
      )
    : []
  try {
    document.body.append(field)
    field.focus({ preventScroll: true })
    if (active !== attempt || document.activeElement !== field) return false
    field.select()
    const range = document.createRange()
    range.selectNodeContents(field)
    selection?.removeAllRanges()
    selection?.addRange(range)
    field.setSelectionRange(0, value.length)
    return (
      active === attempt &&
      document.activeElement === field &&
      document.execCommand('copy') === true
    )
  } finally {
    const restore = document.activeElement === field
    field.remove()
    if (restore) {
      try {
        if (focus instanceof HTMLElement && focus.isConnected) {
          focus.focus({ preventScroll: true })
        }
        selection?.removeAllRanges()
        for (const range of ranges) selection?.addRange(range)
      } catch {
        // Restoration cannot change the result of a completed copy.
      }
    }
  }
}

export function CopyButton({
  value,
  children,
  className,
  variant = 'ghost',
  size = 'icon',
  'aria-label': label,
}: {
  value: string
  children?: ReactNode
  className?: string
  variant?: 'ghost' | 'outline' | 'default'
  size?: 'sm' | 'icon'
  'aria-label'?: string
}) {
  const { t } = useTranslation()
  const source = useMemo(
    () => ({
      id: Symbol(),
      write: (attempt: Attempt) => write(value, attempt),
    }),
    [value]
  )
  const [copiedId, setCopiedId] = useState<symbol | null>(null)
  const copied = copiedId === source.id
  useLayoutEffect(() => {
    return () => {
      if (active?.owner === source.id) cancel()
    }
  }, [source.id])

  async function copy() {
    active?.mark(null)
    cancel()
    const attempt: Attempt = { owner: source.id, mark: setCopiedId }
    active = attempt
    const ok = await source.write(attempt).catch(() => false)
    if (active !== attempt) return
    if (!ok) {
      attempt.error = toast.error(t('Failed to copy to clipboard'))
      return
    }
    setCopiedId(source.id)
    attempt.timer = window.setTimeout(() => {
      if (active !== attempt) return
      active = undefined
      setCopiedId(null)
    }, 2000)
  }

  return (
    <Button
      variant={variant}
      size={size}
      className={cn('shrink-0', className)}
      onClick={copy}
      aria-label={copied ? t('Copied') : (label ?? t('Copy to clipboard'))}
    >
      {copied ? <Check className='text-success' /> : <Copy />}
      {children}
    </Button>
  )
}
