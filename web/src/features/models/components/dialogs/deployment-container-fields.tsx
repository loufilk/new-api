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
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { JsonCodeEditor } from '@/components/json-code-editor'
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'

type ContainerFields = Partial<
  Record<
    | 'entrypoint'
    | 'args'
    | 'registry_username'
    | 'registry_secret'
    | 'env_json'
    | 'secret_env_json',
    string
  >
>

export function DeploymentTextFields({
  group,
}: {
  group: 'process' | 'registry'
}) {
  const { t } = useTranslation()
  const { control } = useFormContext<ContainerFields>()
  const fields =
    group === 'process'
      ? ([
          {
            name: 'entrypoint',
            label: t('Entrypoint (space separated)'),
            input: { placeholder: 'bash -lc' },
          },
          {
            name: 'args',
            label: t('Args (space separated)'),
            input: { placeholder: '--foo bar' },
          },
        ] as const)
      : ([
          {
            name: 'registry_username',
            label: t('Registry username'),
            input: { autoComplete: 'off' },
          },
          {
            name: 'registry_secret',
            label: t('Registry secret'),
            input: { type: 'password', autoComplete: 'off' },
          },
        ] as const)
  return fields.map(({ name, label, input }) => (
    <FormField
      key={name}
      control={control}
      name={name}
      render={({ field }) => (
        <FormItem>
          <FormLabel>{label}</FormLabel>
          <FormControl>
            <Input {...input} {...field} />
          </FormControl>
          <FormMessage />
        </FormItem>
      )}
    />
  ))
}

export function DeploymentEnvironmentField({
  name,
  label,
}: {
  name: 'env_json' | 'secret_env_json'
  label: string
}) {
  const { control } = useFormContext<ContainerFields>()
  return (
    <FormField
      control={control}
      name={name}
      render={({ field }) => (
        <FormItem>
          <FormLabel>{label}</FormLabel>
          <FormControl>
            <JsonCodeEditor
              value={field.value || ''}
              onChange={field.onChange}
              name={field.name}
              onBlur={field.onBlur}
              textareaRef={field.ref}
              placeholder={
                name === 'env_json' ? '{"KEY":"VALUE"}' : '{"SECRET":"VALUE"}'
              }
              heightClassName='h-40 min-h-40 max-h-40'
            />
          </FormControl>
          <FormMessage />
        </FormItem>
      )}
    />
  )
}
