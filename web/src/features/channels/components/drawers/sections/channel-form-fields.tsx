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
import type { ReactNode } from 'react'
import { type FieldPathByValue, useFormContext } from 'react-hook-form'

import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { cn } from '@/lib/utils'

import type { ChannelFormValues } from '../../../lib'

type TextFieldName = FieldPathByValue<ChannelFormValues, string | undefined>
type NumberFieldName = FieldPathByValue<ChannelFormValues, number | undefined>
type SwitchFieldName = FieldPathByValue<ChannelFormValues, boolean | undefined>

type FieldTextProps = {
  label: ReactNode
  description?: ReactNode
  required?: boolean
}

export function ChannelTextField(
  props: FieldTextProps & {
    name: TextFieldName
    placeholder?: string
    /** Turns the field into a text area of this height. */
    rows?: number
    disabled?: boolean
  }
) {
  const form = useFormContext<ChannelFormValues>()
  return (
    <FormField
      control={form.control}
      name={props.name}
      render={({ field }) => {
        const control = {
          ...field,
          value: field.value ?? '',
          placeholder: props.placeholder,
          disabled: props.disabled,
        }
        return (
          <FormItem>
            <FormLabel required={props.required}>{props.label}</FormLabel>
            <FormControl>
              {props.rows ? (
                <Textarea rows={props.rows} {...control} />
              ) : (
                <Input {...control} />
              )}
            </FormControl>
            {props.description && (
              <FormDescription>{props.description}</FormDescription>
            )}
            <FormMessage />
          </FormItem>
        )
      }}
    />
  )
}

export function ChannelNumberField(
  props: FieldTextProps & { name: NumberFieldName }
) {
  const form = useFormContext<ChannelFormValues>()
  return (
    <FormField
      control={form.control}
      name={props.name}
      render={({ field }) => (
        <FormItem>
          <FormLabel required={props.required}>{props.label}</FormLabel>
          <FormControl>
            <Input
              type='number'
              placeholder='0'
              {...field}
              onChange={(event) => field.onChange(Number(event.target.value))}
            />
          </FormControl>
          {props.description && (
            <FormDescription>{props.description}</FormDescription>
          )}
          <FormMessage />
        </FormItem>
      )}
    />
  )
}

/** A setting on the left, its switch on the right. */
export function ChannelSwitchRow(
  props: FieldTextProps & {
    checked: boolean
    onCheckedChange: (checked: boolean) => void
    disabled?: boolean
  }
) {
  return (
    <FormItem className='flex items-center justify-between gap-4'>
      <div className='min-w-0 space-y-0.5'>
        <FormLabel>{props.label}</FormLabel>
        {props.description && (
          <FormDescription>{props.description}</FormDescription>
        )}
        <FormMessage />
      </div>
      <FormControl>
        <Switch
          disabled={props.disabled}
          checked={props.checked}
          onCheckedChange={props.onCheckedChange}
        />
      </FormControl>
    </FormItem>
  )
}

export function ChannelSwitchField(
  props: FieldTextProps & { name: SwitchFieldName; disabled?: boolean }
) {
  const form = useFormContext<ChannelFormValues>()
  return (
    <FormField
      control={form.control}
      name={props.name}
      render={({ field }) => (
        <ChannelSwitchRow
          label={props.label}
          description={props.description}
          disabled={props.disabled}
          checked={field.value === true}
          onCheckedChange={field.onChange}
        />
      )}
    />
  )
}

export function ChannelSelectField(
  props: FieldTextProps & {
    name: TextFieldName
    options: Array<{ value: string; label: string }>
    /** Shown as selected while the field is empty. */
    fallback?: string
    onChange?: (value: string) => void
    onLabelClick?: () => void
    disabled?: boolean
  }
) {
  const form = useFormContext<ChannelFormValues>()
  return (
    <FormField
      control={form.control}
      name={props.name}
      render={({ field }) => (
        <FormItem>
          <FormLabel
            required={props.required}
            onClick={props.onLabelClick}
            className={cn(props.onLabelClick && 'cursor-pointer select-none')}
          >
            {props.label}
          </FormLabel>
          <Select
            disabled={props.disabled}
            items={props.options}
            value={field.value || props.fallback}
            onValueChange={(value) => {
              // Removing the selected option also fires a null change. Keep
              // the value that was just chosen.
              if (!value) return
              field.onChange(value)
              props.onChange?.(value)
            }}
          >
            <FormControl>
              <SelectTrigger disabled={props.disabled}>
                <SelectValue />
              </SelectTrigger>
            </FormControl>
            <SelectContent alignItemWithTrigger={false}>
              <SelectGroup>
                {props.options.map((option) => (
                  <SelectItem key={option.value} value={option.value}>
                    {option.label}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
          {props.description && (
            <FormDescription>{props.description}</FormDescription>
          )}
          <FormMessage />
        </FormItem>
      )}
    />
  )
}
