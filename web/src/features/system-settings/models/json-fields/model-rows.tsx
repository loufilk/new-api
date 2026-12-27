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
import { useQuery } from '@tanstack/react-query'
import { Plus, Trash2 } from 'lucide-react'
import { useMemo, useRef, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { ComboboxInput } from '@/components/ui/combobox-input'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { getEnabledModels } from '@/features/channels/api'
import { requireServerSuccess } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import {
  GEMINI_VERSIONS,
  isHeaderName,
  nextRowId,
  type ModelHeaderRow,
  type ModelValueRow,
  type ModelValues,
} from './formats'
import { JsonFieldGroup } from './json-field'

type EditorProps<Content> = {
  content: Content
  onChange: (content: Content) => void
  invalid: boolean
}

/** The models of the site. Any other name can be typed as well. */
function useModelOptions() {
  const query = useQuery({
    queryKey: ['enabled-models'],
    queryFn: async () => requireServerSuccess(await getEnabledModels()),
    meta: { errorToast: false },
  })
  const models = query.data?.data
  return useMemo(
    () => (models ?? []).map((model) => ({ value: model, label: model })),
    [models]
  )
}

function ModelInput(props: {
  value: string
  onChange: (model: string) => void
  label: string
  invalid: boolean
  options: ReturnType<typeof useModelOptions>
}) {
  const { t } = useTranslation()
  return (
    <ComboboxInput
      options={props.options}
      value={props.value}
      onValueChange={props.onChange}
      allowCustomValue
      openOnFocus={false}
      placeholder={t('Full model name')}
      aria-label={props.label}
      aria-invalid={props.invalid || undefined}
    />
  )
}

/** Columns, rows and a button for a new row. */
function RowList<Row extends { id: number }>(props: {
  rows: Row[]
  titles: string[]
  grid: string
  titlesClassName?: string
  addLabel: string
  onAdd: () => void
  onDelete: (row: Row) => void
  canDelete?: (row: Row) => boolean
  children: (row: Row, number: number) => ReactNode
}) {
  const { t } = useTranslation()
  const addButton = useRef<HTMLButtonElement>(null)
  return (
    <JsonFieldGroup>
      {props.rows.length > 0 && (
        <div
          aria-hidden='true'
          className={cn(
            'text-muted-foreground grid gap-2 text-xs',
            props.grid,
            props.titlesClassName
          )}
        >
          {props.titles.map((title) => (
            <span key={title}>{title}</span>
          ))}
          <span className='w-8' />
        </div>
      )}
      {props.rows.map((row, index) => (
        <div key={row.id} className={cn('grid items-center gap-2', props.grid)}>
          {props.children(row, index + 1)}
          {props.canDelete?.(row) === false ? (
            <span className='w-8' />
          ) : (
            <Button
              type='button'
              variant='ghost'
              size='icon'
              aria-label={t('Delete row {{number}}', { number: index + 1 })}
              onClick={() => {
                props.onDelete(row)
                addButton.current?.focus()
              }}
            >
              <Trash2 className='size-4' aria-hidden='true' />
            </Button>
          )}
        </div>
      ))}
      <Button
        ref={addButton}
        type='button'
        variant='outline'
        size='sm'
        className='justify-self-start'
        onClick={props.onAdd}
      >
        <Plus className='size-4' aria-hidden='true' />
        {props.addLabel}
      </Button>
    </JsonFieldGroup>
  )
}

/** One value for all models, and other values for single models. */
function ModelValueRows(
  props: EditorProps<ModelValues> & {
    valueTitle: string
    isInvalidValue: (value: string) => boolean
    children: (props: {
      row: ModelValueRow
      label: string
      invalid: boolean
      onChange: (value: string) => void
    }) => ReactNode
  }
) {
  const { t } = useTranslation()
  const options = useModelOptions()
  const rows = [
    ...props.content.filter((row) => row.isDefault),
    ...props.content.filter((row) => !row.isDefault),
  ]
  const update = (id: number, change: Partial<ModelValueRow>) =>
    props.onChange(
      props.content.map((row) => (row.id === id ? { ...row, ...change } : row))
    )
  const isInvalidModel = (row: ModelValueRow) =>
    props.invalid &&
    (row.model.trim()
      ? props.content.some(
          (other) => other !== row && other.model.trim() === row.model.trim()
        )
      : row.value.trim() !== '')

  return (
    <RowList
      rows={rows}
      titles={[t('Model'), props.valueTitle]}
      grid='grid-cols-[minmax(0,1fr)_6.5rem_auto] sm:grid-cols-[minmax(0,1fr)_minmax(6.5rem,12rem)_auto]'
      addLabel={t('Add model')}
      onAdd={() =>
        props.onChange([
          ...props.content,
          { id: nextRowId(props.content), model: '', value: '' },
        ])
      }
      onDelete={(row) =>
        props.onChange(props.content.filter((other) => other.id !== row.id))
      }
      canDelete={(row) => !row.isDefault}
    >
      {(row, number) => (
        <>
          {row.isDefault ? (
            <span className='text-sm'>{t('All other models')}</span>
          ) : (
            <ModelInput
              value={row.model}
              onChange={(model) => update(row.id, { model })}
              label={`${t('Model')} ${number}`}
              invalid={isInvalidModel(row)}
              options={options}
            />
          )}
          {props.children({
            row,
            label: row.isDefault
              ? `${props.valueTitle}: ${t('All other models')}`
              : `${props.valueTitle} ${number}`,
            invalid:
              props.invalid &&
              (row.value.trim()
                ? props.isInvalidValue(row.value.trim())
                : row.model.trim() !== '' && !row.isDefault),
            onChange: (value) => update(row.id, { value }),
          })}
        </>
      )}
    </RowList>
  )
}

export function MaxTokensRows(props: EditorProps<ModelValues>) {
  const { t } = useTranslation()
  return (
    <ModelValueRows
      {...props}
      valueTitle={t('Max Tokens')}
      isInvalidValue={(value) =>
        !/^\d+$/.test(value) || !Number.isSafeInteger(Number(value))
      }
    >
      {(cell) => (
        <Input
          inputMode='numeric'
          value={cell.row.value}
          onChange={(event) => cell.onChange(event.target.value)}
          // What the server uses while there is no value.
          placeholder={cell.row.isDefault ? '8192' : undefined}
          aria-label={cell.label}
          aria-invalid={cell.invalid || undefined}
        />
      )}
    </ModelValueRows>
  )
}

/** A stored version the server does not know has to stay visible. */
const versions = (stored: string) =>
  stored && !GEMINI_VERSIONS.includes(stored)
    ? [...GEMINI_VERSIONS, stored]
    : GEMINI_VERSIONS

export function GeminiVersionRows(props: EditorProps<ModelValues>) {
  const { t } = useTranslation()
  return (
    <ModelValueRows
      {...props}
      valueTitle={t('Version')}
      isInvalidValue={(value) => !GEMINI_VERSIONS.includes(value)}
    >
      {(cell) => (
        <NativeSelect
          className='w-full'
          // What the server uses while there is no value.
          value={cell.row.value || (cell.row.isDefault ? 'v1beta' : '')}
          onChange={(event) => cell.onChange(event.target.value)}
          aria-label={cell.label}
          aria-invalid={cell.invalid || undefined}
        >
          {!cell.row.isDefault && (
            <NativeSelectOption value='' disabled>
              {t('Select version')}
            </NativeSelectOption>
          )}
          {versions(cell.row.value).map((version) => (
            <NativeSelectOption key={version} value={version}>
              {version}
            </NativeSelectOption>
          ))}
        </NativeSelect>
      )}
    </ModelValueRows>
  )
}

export function ModelHeaderRows(props: EditorProps<ModelHeaderRow[]>) {
  const { t } = useTranslation()
  const options = useModelOptions()
  const update = (id: number, change: Partial<ModelHeaderRow>) =>
    props.onChange(
      props.content.map((row) => (row.id === id ? { ...row, ...change } : row))
    )
  const isRepeated = (row: ModelHeaderRow) =>
    props.content.some(
      (other) =>
        other !== row &&
        other.model.trim() === row.model.trim() &&
        other.header.trim() === row.header.trim()
    )
  const isEmpty = (row: ModelHeaderRow) =>
    !row.model.trim() && !row.header.trim() && !row.value.trim()

  return (
    <RowList
      rows={props.content}
      titles={[t('Model'), t('Header'), t('Value')]}
      grid='grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] sm:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_minmax(0,1.2fr)_auto]'
      titlesClassName='hidden sm:grid'
      addLabel={t('Add header')}
      onAdd={() =>
        props.onChange([
          ...props.content,
          { id: nextRowId(props.content), model: '', header: '', value: '' },
        ])
      }
      onDelete={(row) =>
        props.onChange(props.content.filter((other) => other.id !== row.id))
      }
    >
      {(row, number) => {
        const check = props.invalid && !isEmpty(row)
        return (
          <>
            <div className='col-span-3 sm:col-span-1'>
              <ModelInput
                value={row.model}
                onChange={(model) => update(row.id, { model })}
                label={`${t('Model')} ${number}`}
                invalid={check && !row.model.trim()}
                options={options}
              />
            </div>
            <Input
              value={row.header}
              onChange={(event) =>
                update(row.id, { header: event.target.value })
              }
              placeholder='anthropic-beta'
              aria-label={`${t('Header')} ${number}`}
              aria-invalid={
                (check &&
                  (!isHeaderName(row.header.trim()) || isRepeated(row))) ||
                undefined
              }
            />
            <Input
              value={row.value}
              onChange={(event) =>
                update(row.id, { value: event.target.value })
              }
              aria-label={`${t('Value')} ${number}`}
              aria-invalid={(check && !row.value.trim()) || undefined}
            />
          </>
        )
      }}
    </RowList>
  )
}
