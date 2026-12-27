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
import { useQueryClient } from '@tanstack/react-query'
import {
  createContext,
  useContext,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
  type ReactNode,
} from 'react'
import {
  useFormState,
  type FieldValues,
  type UseFormReturn,
} from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { PageFooterPortal } from '@/components/layout'
import { Button } from '@/components/ui/button'

import { countChanges } from '../utils/count-changes'
import { FormNavigationGuard } from './form-navigation-guard'
import { SettingsForm } from './settings-form-layout'

type SaveHandlers = {
  save: () => unknown
  discard: () => void
}

type SaveState = {
  changes: number
  canSave: boolean
}

type SaveRegistry = {
  handlers: Map<string, SaveHandlers>
  update: (id: string, state: SaveState) => void
  remove: (id: string) => void
}

const SaveRegistryContext = createContext<SaveRegistry | null>(null)
const RevealContext = createContext<() => void>(() => undefined)

/**
 * Every form on a settings page reports its unsaved changes here. One bar at
 * the bottom of the page appears as soon as there are any, and saves or undoes
 * all of them. Leaving the page with unsaved changes asks first.
 */
export function SettingsSaveProvider(props: {
  keepsForms?: (from: string, to: string) => boolean
  children: ReactNode
}) {
  const client = useQueryClient()
  const [handlers] = useState(() => new Map<string, SaveHandlers>())
  const [states, setStates] = useState<Record<string, SaveState>>({})
  const [saving, setSaving] = useState(false)

  const registry = useMemo<SaveRegistry>(
    () => ({
      handlers,
      update: (id, state) =>
        setStates((previous) => ({ ...previous, [id]: state })),
      remove: (id) =>
        setStates(({ [id]: _removed, ...remaining }) => remaining),
    }),
    [handlers]
  )

  const pending = Object.entries(states).filter(
    ([, state]) => state.changes > 0
  )
  const changes = pending.reduce((sum, [, state]) => sum + state.changes, 0)

  const save = async () => {
    setSaving(true)
    try {
      for (const [id, state] of pending) {
        if (!state.canSave) continue
        try {
          await handlers.get(id)?.save()
        } catch {
          // The request already reported the error. Save the other forms.
        }
      }
      // The forms compare with what the server stored, so read it again before
      // the bar decides whether anything is left to save.
      await client.invalidateQueries({ queryKey: ['system-options'] })
    } finally {
      setSaving(false)
    }
  }

  return (
    <SaveRegistryContext.Provider value={registry}>
      {props.children}
      <FormNavigationGuard
        when={changes > 0 || saving}
        keepsForms={props.keepsForms}
      />
      {(changes > 0 || saving) && (
        <SettingsSaveBar
          changes={changes}
          saving={saving}
          canSave={pending.some(([, state]) => state.canSave)}
          onSave={() => void save()}
          onDiscard={() => {
            for (const [id] of pending) handlers.get(id)?.discard()
          }}
        />
      )}
    </SaveRegistryContext.Provider>
  )
}

function SettingsSaveBar(props: {
  changes: number
  saving: boolean
  canSave: boolean
  onSave: () => void
  onDiscard: () => void
}) {
  const { t } = useTranslation()
  return (
    <PageFooterPortal>
      <div
        role='region'
        aria-label={t('Unsaved changes')}
        className='flex flex-wrap items-center justify-between gap-x-4 gap-y-2'
      >
        <p role='status' className='text-sm font-medium'>
          {props.saving
            ? t('Saving...')
            : t('Unsaved changes: {{count}}', { count: props.changes })}
        </p>
        <div className='flex items-center gap-2'>
          <Button
            type='button'
            variant='outline'
            disabled={props.saving}
            onClick={props.onDiscard}
          >
            {t('Undo')}
          </Button>
          <Button
            type='button'
            disabled={props.saving || !props.canSave}
            onClick={props.onSave}
          >
            {t('Save')}
          </Button>
        </div>
      </div>
    </PageFooterPortal>
  )
}

/** Lets a form bring its tab to the front when a field needs correcting. */
export function SettingsRevealProvider(props: {
  onReveal: () => void
  children: ReactNode
}) {
  return (
    <RevealContext.Provider value={props.onReveal}>
      {props.children}
    </RevealContext.Provider>
  )
}

type SettingsSaveEntryProps = {
  /** Number of unsaved changes; zero hides this entry from the bar. */
  changes: number
  onSave: () => unknown
  onDiscard: () => void
  isSaveDisabled?: boolean
}

/** Adds settings that are not kept in a react-hook-form form to the save bar. */
export function SettingsSaveEntry(props: SettingsSaveEntryProps) {
  const registry = useContext(SaveRegistryContext)
  const id = useId()
  const canSave = !props.isSaveDisabled

  useEffect(() => {
    registry?.handlers.set(id, { save: props.onSave, discard: props.onDiscard })
  })
  useEffect(() => {
    registry?.update(id, { changes: props.changes, canSave })
  }, [registry, id, props.changes, canSave])
  useEffect(
    () => () => {
      registry?.handlers.delete(id)
      registry?.remove(id)
    },
    [registry, id]
  )
  return null
}

type FormSaveOptions<T extends FieldValues, Output> = {
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  form: UseFormReturn<T, any, Output>
  onSubmit: (values: Output) => unknown
  onDiscard?: () => void
  isSaveDisabled?: boolean
  /**
   * The form stores its own saved values, for example because it asks for a
   * confirmation first or handles a failed request itself.
   */
  tracksSavedValues?: boolean
}

type SettingsSaveFormProps<T extends FieldValues, Output> = FormSaveOptions<
  T,
  Output
> &
  Omit<ComponentProps<'form'>, 'onSubmit'> & {
    /** Changes kept outside the form, such as a list with its own dialog. */
    otherChanges?: number
    /** Leaves the arrangement of the fields to the children. */
    plain?: boolean
  }

/**
 * A settings form that reports to the save bar at the bottom of the page.
 * Pressing Enter in a field saves the same way as the bar does.
 */
export function SettingsSaveForm<T extends FieldValues, Output>(
  props: SettingsSaveFormProps<T, Output>
) {
  const {
    form,
    onSubmit,
    onDiscard,
    isSaveDisabled,
    tracksSavedValues,
    otherChanges = 0,
    plain,
    children,
    ...formProps
  } = props
  const reveal = useContext(RevealContext)
  const { isDirty, dirtyFields } = useFormState({ control: form.control })
  const running = useRef(false)
  // Individual fields become dirty before the async schema resolver reports
  // the aggregate flag. Show edits as soon as either source records them.
  const formChanges = Math.max(Number(isDirty), countChanges(dirtyFields))
  const changes = formChanges + otherChanges

  const save = async () => {
    if (running.current || isSaveDisabled || changes === 0) return
    running.current = true
    const submitted = structuredClone(form.getValues())
    let saved = false
    try {
      await form.handleSubmit(async (values) => {
        // Forms with local validation may report a handled failure without
        // throwing. Never acknowledge unsaved fields in that case.
        saved = (await onSubmit(values)) !== false
      }, reveal)()
    } catch {
      // The request already reported the error. The changes stay in the bar.
    } finally {
      running.current = false
    }
    // Secrets are never sent back, so the server's answer alone would leave
    // them marked as unsaved.
    if (saved && !tracksSavedValues) form.resetDefaultValues(submitted)
  }

  const FormElement = plain ? 'form' : SettingsForm
  return (
    <FormElement
      {...formProps}
      onSubmit={(event) => {
        // A form in a dialog opened from here also sends its submit event to
        // this form. Saving that dialog must not save the page.
        if (event.target !== event.currentTarget) return
        event.preventDefault()
        void save()
      }}
    >
      <SettingsSaveEntry
        changes={changes}
        onSave={save}
        onDiscard={onDiscard ?? (() => form.reset())}
        isSaveDisabled={isSaveDisabled}
      />
      {children}
    </FormElement>
  )
}
