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
import { useId, useRef, useState, type KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'

import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { cn } from '@/lib/utils'

import { PromptAssistButton } from '../../components/prompt-assist-button'
import type { DraftFile } from '../../stores/draft-store'
import { findMentionStart, insertMention } from '../lib/mentions'

type PromptFieldProps = {
  value: string
  onChange: (value: string) => void
  /** Ctrl/Cmd+Enter. */
  onSubmit: () => void
  /** Attached reference images that `@` can point at. */
  references: DraftFile[]
}

/** Prompt box with "帮写提示词" and the `@` reference picker. */
export function PromptField(props: PromptFieldProps) {
  const { t } = useTranslation()
  const id = useId()
  const textarea = useRef<HTMLTextAreaElement>(null)
  const [mentionStart, setMentionStart] = useState<number | null>(null)
  const [active, setActive] = useState(0)
  const picking = mentionStart !== null && props.references.length > 0
  const activeIndex = Math.min(active, props.references.length - 1)

  const track = (text: string, caret: number) => {
    setMentionStart(findMentionStart(text, caret))
    setActive(0)
  }

  const pick = (index: number) => {
    const element = textarea.current
    if (!element || mentionStart === null) return
    const next = insertMention(
      props.value,
      mentionStart,
      element.selectionStart,
      index + 1
    )
    props.onChange(next.text)
    setMentionStart(null)
    // The caret can only be placed once React has written the new value.
    requestAnimationFrame(() => {
      element.focus()
      element.setSelectionRange(next.caret, next.caret)
    })
  }

  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key === 'Enter' && (event.ctrlKey || event.metaKey)) {
      event.preventDefault()
      props.onSubmit()
      return
    }
    if (!picking) return
    const count = props.references.length
    if (event.key === 'ArrowDown') {
      event.preventDefault()
      setActive((activeIndex + 1) % count)
    } else if (event.key === 'ArrowUp') {
      event.preventDefault()
      setActive((activeIndex - 1 + count) % count)
    } else if (event.key === 'Enter' || event.key === 'Tab') {
      event.preventDefault()
      pick(activeIndex)
    } else if (event.key === 'Escape') {
      event.preventDefault()
      setMentionStart(null)
    }
  }

  return (
    <div className='flex flex-col gap-1.5'>
      <div className='flex min-h-7 items-center justify-between gap-2'>
        <Label htmlFor={id}>{t('Prompt text')}</Label>
        <PromptAssistButton
          kind='image'
          prompt={props.value}
          onResult={props.onChange}
        />
      </div>
      <div className='relative'>
        <Textarea
          id={id}
          ref={textarea}
          value={props.value}
          rows={4}
          className='min-h-28'
          placeholder={t('Describe the image you want')}
          role='combobox'
          aria-autocomplete='list'
          aria-expanded={picking}
          aria-controls={picking ? `${id}-mentions` : undefined}
          aria-activedescendant={
            picking ? `${id}-mention-${activeIndex}` : undefined
          }
          onChange={(event) => {
            props.onChange(event.target.value)
            track(event.target.value, event.target.selectionStart)
          }}
          onKeyDown={onKeyDown}
          onBlur={() => setMentionStart(null)}
        />
        {picking ? (
          <ul
            id={`${id}-mentions`}
            role='listbox'
            aria-label={t('Reference an attached image')}
            className='bg-popover text-popover-foreground absolute top-full left-0 z-20 mt-1 flex max-h-56 w-56 max-w-full flex-col gap-0.5 overflow-y-auto rounded-lg border p-1 shadow-md'
          >
            {props.references.map((item, index) => (
              <li
                key={item.id}
                id={`${id}-mention-${index}`}
                role='option'
                aria-selected={index === activeIndex}
                className={cn(
                  'flex cursor-pointer items-center gap-2 rounded-md p-1 text-sm',
                  index === activeIndex && 'bg-accent text-accent-foreground'
                )}
                // Keep focus in the prompt so the caret position survives.
                onPointerDown={(event) => event.preventDefault()}
                onClick={() => pick(index)}
              >
                <img
                  src={item.previewUrl}
                  alt=''
                  className='size-8 rounded object-cover'
                />
                {t('Image {{index}}', { index: index + 1 })}
              </li>
            ))}
          </ul>
        ) : null}
      </div>
      <p className='text-muted-foreground text-xs'>
        {t('Press Ctrl+Enter to generate.')}
      </p>
    </div>
  )
}
