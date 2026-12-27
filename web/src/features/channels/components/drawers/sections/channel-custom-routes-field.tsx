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
import { Route } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'

import { getAdvancedCustomStats } from '../../../lib'
import { useChannelEditorContext } from '../channel-editor-context'

const VISIBLE_ROUTE_TYPES = 3

/** Summary of an Advanced Custom channel's routes and the way to edit them. */
export function ChannelCustomRoutesField() {
  const { t } = useTranslation()
  const { form, values, setRoutesEditorOpen } = useChannelEditorContext()
  const stats = useMemo(
    () => getAdvancedCustomStats(values.advanced_custom),
    [values.advanced_custom]
  )
  const hiddenCount = stats.routeTypeLabels.length - VISIBLE_ROUTE_TYPES

  return (
    <FormField
      control={form.control}
      name='advanced_custom'
      render={({ field }) => (
        <FormItem className='space-y-3 border-y py-4'>
          <div className='flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between'>
            <div className='space-y-2'>
              <FormLabel>{t('Advanced Custom Routes')}</FormLabel>
              <div className='flex flex-wrap gap-2'>
                <Badge variant='secondary'>
                  {t('Routes')}: {stats.routeCount}
                </Badge>
                {stats.routeTypeLabels
                  .slice(0, VISIBLE_ROUTE_TYPES)
                  .map((label) => (
                    <Badge
                      key={label}
                      variant='outline'
                      className='max-w-[12rem]'
                      title={label}
                    >
                      <span className='truncate'>{label}</span>
                    </Badge>
                  ))}
                {hiddenCount > 0 && (
                  <Badge
                    variant='outline'
                    title={stats.routeTypeLabels.join(', ')}
                  >
                    +{hiddenCount}
                  </Badge>
                )}
                {!stats.valid && (
                  <Badge variant='destructive'>{t('Incomplete')}</Badge>
                )}
              </div>
            </div>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => setRoutesEditorOpen(true)}
            >
              <Route aria-hidden='true' />
              {t('Configure routes')}
            </Button>
          </div>
          <FormControl>
            <input type='hidden' {...field} />
          </FormControl>
          <FormMessage />
        </FormItem>
      )}
    />
  )
}
