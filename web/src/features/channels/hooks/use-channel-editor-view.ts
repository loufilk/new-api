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

import { isAdvancedChannelField } from '../lib/channel-configuration'

const FOCUSABLE =
  'input:not([type="hidden"]), textarea, button, [contenteditable="true"], [tabindex]:not([tabindex="-1"])'

type ChannelEditorViewParams = {
  open: boolean
  isEditing: boolean
  channelId: number | null
}

/** Which part of the editor is on screen and which field asks for attention. */
export function useChannelEditorView(props: ChannelEditorViewParams) {
  const { open, isEditing } = props
  const formRef = useRef<HTMLFormElement>(null)
  const providerControlRef = useRef<HTMLButtonElement>(null)

  const requestedSide = isEditing ? 'left' : 'right'
  const [side, setSide] = useState<'left' | 'right'>(requestedSide)
  // The parent clears currentRow as soon as closing starts. Keep the last
  // open direction until the next opening, including the entire exit animation.
  if (open && side !== requestedSide) {
    setSide(requestedSide)
  }

  const [advancedOpen, setAdvancedOpen] = useState(false)
  const [errorPending, setErrorPending] = useState(false)
  const [providerChosen, setProviderChosen] = useState(false)
  // Until the admin opens or leaves the provider list, new channels start with
  // it and saved channels start with their form.
  const [pickerToggled, setPickerToggled] = useState<boolean | null>(null)
  const [modelConfiguration, setModelConfiguration] = useState<{
    pluginKey?: string
  } | null>(null)

  const session = open ? (props.channelId ?? 'new') : null
  const [shownSession, setShownSession] = useState(session)
  if (shownSession !== session) {
    setShownSession(session)
    setAdvancedOpen(false)
    setErrorPending(false)
    setProviderChosen(false)
    setPickerToggled(null)
    setModelConfiguration(null)
  }

  const choosingProvider = pickerToggled ?? !isEditing
  const wasChoosingProvider = useRef(false)
  useEffect(() => {
    if (open && wasChoosingProvider.current && !choosingProvider) {
      providerControlRef.current?.focus({ preventScroll: true })
    }
    wasChoosingProvider.current = choosingProvider
  }, [open, choosingProvider])

  useEffect(() => {
    if (!errorPending || choosingProvider) return
    const frame = window.requestAnimationFrame(() => {
      const invalid = formRef.current?.querySelector<HTMLElement>(
        '[aria-invalid="true"]'
      )
      const item = invalid?.closest<HTMLElement>('[data-slot="form-item"]')
      const target = invalid?.matches(FOCUSABLE)
        ? invalid
        : item?.querySelector<HTMLElement>(FOCUSABLE)
      item?.scrollIntoView({ block: 'center', behavior: 'smooth' })
      target?.focus({ preventScroll: true })
      setErrorPending(false)
    })
    return () => window.cancelAnimationFrame(frame)
  }, [errorPending, advancedOpen, choosingProvider])

  const chooseProvider = useCallback(() => {
    setProviderChosen(true)
    setPickerToggled(false)
  }, [])
  const showErrors = useCallback((...fields: string[]) => {
    if (fields.some(isAdvancedChannelField)) setAdvancedOpen(true)
    setErrorPending(true)
  }, [])
  const showBlock = useCallback((block: 'models' | 'mapping') => {
    const target = formRef.current?.querySelector<HTMLElement>(
      `[data-channel-block="${block}"]`
    )
    target?.focus({ preventScroll: true })
    target?.scrollIntoView({ block: 'center', behavior: 'smooth' })
  }, [])

  return {
    formRef,
    providerControlRef,
    side,
    advancedOpen,
    setAdvancedOpen,
    providerChosen,
    choosingProvider,
    setChoosingProvider: setPickerToggled,
    chooseProvider,
    showErrors,
    showBlock,
    modelConfiguration,
    setModelConfiguration,
  }
}

export type ChannelEditorView = ReturnType<typeof useChannelEditorView>
