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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { MultiSelect } from '@/components/multi-select'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Skeleton } from '@/components/ui/skeleton'
import { adminGroupOption } from '@/lib/admin-group-names'

import { FIELD_DESCRIPTIONS, FIELD_PLACEHOLDERS } from '../../../constants'
import { useChannelEditorContext } from '../channel-editor-context'

export function ChannelGroupsField() {
  const { t } = useTranslation()
  const { form, values, queries } = useChannelEditorContext()
  const groupsData = queries.groupsData
  const selected = values.group
  const options = useMemo(() => {
    if (!groupsData?.data) return []
    return [...new Set([...groupsData.data, ...(selected ?? [])])].map(
      (group) => adminGroupOption(group, groupsData.group_catalog)
    )
  }, [groupsData, selected])

  return (
    <FormField
      control={form.control}
      name='group'
      render={({ field }) => (
        <FormItem>
          <FormLabel required>{t('Groups')}</FormLabel>
          <FormControl>
            {queries.isLoadingGroups ? (
              <Skeleton className='h-10 w-full' />
            ) : (
              <MultiSelect
                searchByLabel
                options={options}
                selected={field.value}
                onChange={field.onChange}
                placeholder={t(FIELD_PLACEHOLDERS.GROUP)}
              />
            )}
          </FormControl>
          <FormDescription>{t(FIELD_DESCRIPTIONS.GROUP)}</FormDescription>
          <FormMessage />
        </FormItem>
      )}
    />
  )
}
