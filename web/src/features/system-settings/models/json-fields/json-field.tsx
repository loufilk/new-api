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
import { useState, type ReactNode } from 'react'
import type { Control, FieldPath, FieldValues } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { JsonCodeEditor } from '@/components/json-code-editor'
import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
  useFormField,
} from '@/components/ui/form'

import type { JsonFormat } from './formats'

type FormProps<Content> = {
  content: Content
  onChange: (content: Content) => void
  invalid: boolean
}

type JsonFieldProps<Content> = {
  label: string
  description: ReactNode
  format: JsonFormat<Content>
  /** The form. Use `FormControl` or `JsonFieldGroup` to connect the label. */
  children: (props: FormProps<Content>) => ReactNode
}

/**
 * What the form shows for the text. A form can hold more than its text, such as
 * a new empty row, so it is only read again when the text changes elsewhere.
 */
function useJsonContent<Content>(
  format: JsonFormat<Content>,
  text: string,
  onTextChange: (text: string) => void
) {
  const [draft, setDraft] = useState(() => ({
    text,
    content: format.read(text),
  }))
  let current = draft
  if (draft.text !== text) {
    current = { text, content: format.read(text) }
    setDraft(current)
  }
  const change = (content: Content) => {
    const next = format.write(content)
    setDraft({ text: next, content })
    onTextChange(next)
  }
  return [current.content, change] as const
}

function JsonFieldContent<Content>(
  props: JsonFieldProps<Content> & {
    name: string
    value: string
    onChange: (text: string) => void
    onBlur: () => void
    controlRef: (element: HTMLElement | null) => void
    invalid: boolean
  }
) {
  const { t } = useTranslation()
  const { formItemId } = useFormField()
  const [content, change] = useJsonContent(
    props.format,
    props.value,
    props.onChange
  )
  const [asCode, setAsCode] = useState(false)
  // Must not switch to the form by itself while the code is being corrected.
  if (content === undefined && !asCode) setAsCode(true)

  return (
    <>
      <div className='flex flex-wrap items-center justify-between gap-x-4 gap-y-1'>
        <FormLabel id={`${formItemId}-label`}>{props.label}</FormLabel>
        <Button
          type='button'
          variant='ghost'
          size='sm'
          className='text-muted-foreground -my-1'
          aria-describedby={`${formItemId}-label`}
          disabled={content === undefined}
          onClick={() => setAsCode(!asCode)}
        >
          {asCode ? t('Back to the form') : t('Advanced: edit as code')}
        </Button>
      </div>
      {asCode || content === undefined ? (
        <>
          <FormControl>
            <JsonCodeEditor
              value={props.value}
              onChange={props.onChange}
              name={props.name}
              onBlur={props.onBlur}
              textareaRef={props.controlRef}
            />
          </FormControl>
          {content === undefined && (
            <p className='text-muted-foreground text-sm'>
              {t(
                'The form cannot show this code. It is available again once the code is corrected.'
              )}
            </p>
          )}
        </>
      ) : (
        props.children({ content, onChange: change, invalid: props.invalid })
      )}
      <FormDescription>{props.description}</FormDescription>
      <FormMessage />
    </>
  )
}

/**
 * A setting that is stored as JSON text, shown as a form. The code stays
 * available, and is what shows when a form could not show all of it.
 */
export function JsonField<Values extends FieldValues, Content, Transformed>(
  props: JsonFieldProps<Content> & {
    control: Control<Values, unknown, Transformed>
    name: FieldPath<Values>
  }
) {
  return (
    <FormField
      control={props.control as unknown as Control<Values>}
      name={props.name}
      render={({ field, fieldState }) => (
        <FormItem data-settings-form-span='full'>
          <JsonFieldContent
            label={props.label}
            description={props.description}
            format={props.format}
            name={field.name}
            value={field.value}
            onChange={field.onChange}
            onBlur={field.onBlur}
            controlRef={field.ref}
            invalid={fieldState.invalid}
          >
            {props.children}
          </JsonFieldContent>
        </FormItem>
      )}
    />
  )
}

/** Several controls that together are one setting. */
export function JsonFieldGroup(props: { children: ReactNode }) {
  const { error, formDescriptionId, formItemId, formMessageId } = useFormField()
  return (
    <div
      role='group'
      id={formItemId}
      aria-labelledby={`${formItemId}-label`}
      aria-describedby={
        error ? `${formDescriptionId} ${formMessageId}` : formDescriptionId
      }
      className='grid min-w-0 gap-2'
    >
      {props.children}
    </div>
  )
}
