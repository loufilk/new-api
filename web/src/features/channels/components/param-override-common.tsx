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
import { useTranslation } from 'react-i18next'

import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import {
  parseOverride,
  REASONING_EFFORTS,
  withCommonOverride,
  type CommonOverrideKey,
} from '../lib/param-override-common'

const NOT_FORCED = 'not_forced'

const NUMBER_FIELDS = [
  { key: 'temperature', label: 'Temperature', min: 0, max: 2, step: 0.1 },
  { key: 'top_p', label: 'Top P', min: 0, max: 1, step: 0.05 },
  { key: 'max_tokens', label: 'Max output tokens', min: 1, step: 1 },
] as const

type ParamOverrideCommonProps = {
  value: string
  onChange: (value: string) => void
  disabled?: boolean
}

export function ParamOverrideCommon(props: ParamOverrideCommonProps) {
  const { t } = useTranslation()
  const override = parseOverride(props.value)

  if (!override) {
    return (
      <p className='text-destructive text-sm'>
        {t('The JSON below has a mistake. Fix it to use these fields again.')}
      </p>
    )
  }

  const set = (key: CommonOverrideKey, value: number | string | undefined) =>
    props.onChange(withCommonOverride(props.value, key, value))
  const effort = override.reasoning_effort
  const items = [
    { value: NOT_FORCED, label: t('Not forced') },
    ...REASONING_EFFORTS.map((value) => ({ value, label: value })),
  ]

  return (
    <div className='grid gap-4 sm:grid-cols-2 lg:grid-cols-4'>
      {NUMBER_FIELDS.map((field) => {
        const current = override[field.key]
        return (
          <div key={field.key} className='grid gap-1.5'>
            <Label htmlFor={`override-${field.key}`}>{t(field.label)}</Label>
            <Input
              id={`override-${field.key}`}
              type='number'
              inputMode='decimal'
              min={field.min}
              max={'max' in field ? field.max : undefined}
              step={field.step}
              placeholder={t('Not forced')}
              disabled={props.disabled}
              value={typeof current === 'number' ? current : ''}
              onChange={(event) => {
                const next = event.target.valueAsNumber
                set(field.key, Number.isNaN(next) ? undefined : next)
              }}
            />
          </div>
        )
      })}
      <div className='grid gap-1.5'>
        <Label htmlFor='override-reasoning-effort'>
          {t('Reasoning Effort')}
        </Label>
        <Select
          items={items}
          value={typeof effort === 'string' ? effort : NOT_FORCED}
          disabled={props.disabled}
          onValueChange={(value) =>
            set(
              'reasoning_effort',
              !value || value === NOT_FORCED ? undefined : value
            )
          }
        >
          <SelectTrigger id='override-reasoning-effort' className='w-full'>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {items.map((item) => (
              <SelectItem key={item.value} value={item.value}>
                {item.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
    </div>
  )
}
