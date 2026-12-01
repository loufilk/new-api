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
import { Check, ChevronsUpDown, Star } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { ScrollArea } from '@/components/ui/scroll-area'
import { cn } from '@/lib/utils'

import type { StudioModel } from '../lib/catalog'
import { useStudioPreferencesStore } from '../stores/preferences-store'
import { ChoiceChips } from './choice-chips'

export type ModelFilter = {
  id: string
  label: string
  test: (model: string) => boolean
}

type ModelPickerProps = {
  models: StudioModel[]
  value: string
  onChange: (model: string) => void
  /** Capability filters shown above the list, e.g. "4K" or "reference images". */
  filters?: ModelFilter[]
  disabled?: boolean
}

/** Model selector with search, capability filters and per-account favorites. */
export function ModelPicker(props: ModelPickerProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [filter, setFilter] = useState('all')
  const favorites = useStudioPreferencesStore((state) => state.favoriteModels)
  const toggleFavorite = useStudioPreferencesStore(
    (state) => state.toggleFavoriteModel
  )

  const activeFilter = props.filters?.find((item) => item.id === filter)
  const needle = query.trim().toLowerCase()
  const visible = props.models
    .filter((model) => !needle || model.name.toLowerCase().includes(needle))
    .filter((model) => filter !== 'favorites' || favorites.includes(model.name))
    .filter((model) => !activeFilter || activeFilter.test(model.name))
    .sort(
      (a, b) =>
        Number(favorites.includes(b.name)) - Number(favorites.includes(a.name))
    )

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <Button
            type='button'
            variant='outline'
            className='w-full justify-between'
            disabled={props.disabled || props.models.length === 0}
            aria-label={t('Model')}
          />
        }
      >
        <span className='truncate'>{props.value || t('Select a model')}</span>
        <ChevronsUpDown className='text-muted-foreground' aria-hidden='true' />
      </PopoverTrigger>
      <PopoverContent align='start' className='flex w-80 flex-col gap-2 p-2'>
        <Input
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          placeholder={t('Search models')}
          aria-label={t('Search models')}
        />
        <ChoiceChips
          label={t('Filter models')}
          value={filter}
          onChange={setFilter}
          options={[
            { value: 'all', label: t('All') },
            { value: 'favorites', label: t('Favorites') },
            ...(props.filters ?? []).map((item) => ({
              value: item.id,
              label: item.label,
            })),
          ]}
        />
        <ScrollArea className='max-h-72'>
          {visible.length === 0 ? (
            <p className='text-muted-foreground p-3 text-center text-sm'>
              {t('No matching models')}
            </p>
          ) : (
            <ul className='flex flex-col gap-0.5'>
              {visible.map((model) => {
                const favorite = favorites.includes(model.name)
                return (
                  <li key={model.name} className='flex items-start gap-1'>
                    <button
                      type='button'
                      className={cn(
                        'hover:bg-muted flex min-w-0 flex-1 items-start gap-2 rounded-md p-2 text-start',
                        model.name === props.value && 'bg-muted'
                      )}
                      onClick={() => {
                        props.onChange(model.name)
                        setOpen(false)
                      }}
                    >
                      <Check
                        aria-hidden='true'
                        className={cn(
                          'mt-0.5 size-4 shrink-0',
                          model.name !== props.value && 'invisible'
                        )}
                      />
                      <span className='min-w-0'>
                        <span className='block truncate text-sm font-medium'>
                          {model.name}
                        </span>
                        <span className='text-muted-foreground line-clamp-1 text-xs'>
                          {model.description ||
                            model.vendor ||
                            t('General purpose')}
                        </span>
                      </span>
                    </button>
                    <Button
                      type='button'
                      variant='ghost'
                      size='icon-sm'
                      aria-pressed={favorite}
                      aria-label={
                        favorite
                          ? t('Remove {{name}} from favorites', {
                              name: model.name,
                            })
                          : t('Add {{name}} to favorites', { name: model.name })
                      }
                      onClick={() => toggleFavorite(model.name)}
                    >
                      <Star
                        aria-hidden='true'
                        className={cn(
                          favorite && 'fill-amber-400 text-amber-500'
                        )}
                      />
                    </Button>
                  </li>
                )
              })}
            </ul>
          )}
        </ScrollArea>
      </PopoverContent>
    </Popover>
  )
}
