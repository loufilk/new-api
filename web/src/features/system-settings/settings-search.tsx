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
import { useNavigate } from '@tanstack/react-router'
import type { TFunction } from 'i18next'
import { ArrowRight } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { CommandGroup, CommandItem } from '@/components/ui/command'

import type { SettingTarget } from './components/use-setting-target'
import { SETTINGS_PAGES, settingsUrl } from './pages'
import { SETTINGS_SEARCH_INDEX } from './search-index'

const MAX_RESULTS = 30

type SettingsSearchEntry = {
  id: string
  url: string
  name: string
  /** The page, tab and panel that show it. */
  place: string
  target?: SettingTarget
  /** Known by another name in the menu, so it is offered besides that. */
  isOldName?: boolean
  /** Everything that finds this entry on its own, in lower case. */
  words: string
  /** Narrows a search that has more than one word. */
  context: string
}

/** Pages that used to be settings; they moved next to what they are about. */
const MOVED_PAGES = [
  {
    titleKey: 'Model Pricing',
    placeKey: 'Models',
    url: '/model-management/pricing',
  },
  { titleKey: 'Group Pricing', placeKey: 'Groups', url: '/groups' },
  {
    titleKey: 'Speed billing status',
    placeKey: 'System Info',
    url: '/system-info?tab=speed-billing',
  },
]

function buildEntries(t: TFunction): SettingsSearchEntry[] {
  const entry = (
    id: string,
    url: string,
    key: string,
    placeKeys: string[],
    target?: SettingTarget
  ): SettingsSearchEntry => {
    const name = t(key)
    const place = [...new Set(placeKeys.map((item) => t(item)))].join(' › ')
    const inside = target?.inside ? t(target.inside) : ''
    // The English name is what most guides and forum answers use.
    const words = `${name} ${key} ${inside}`.toLowerCase()
    return {
      id,
      url,
      name,
      place,
      target,
      words,
      context: `${words} ${place} ${placeKeys.join(' ')}`.toLowerCase(),
    }
  }

  const blocks = SETTINGS_PAGES.flatMap((page) =>
    page.blocks.map((block) => ({ ...block, page: page.titleKey }))
  )
  return [
    ...blocks.map((block) =>
      entry(block.address, settingsUrl(block.address), block.titleKey, [
        block.page,
      ])
    ),
    ...MOVED_PAGES.map((page) => ({
      ...entry(page.url, page.url, page.titleKey, [page.placeKey]),
      isOldName: true,
    })),
    ...SETTINGS_SEARCH_INDEX.flatMap((group) => {
      const block = blocks.find((item) => item.address === group.address)
      const placeKeys = [
        block?.page ?? '',
        block?.titleKey ?? '',
        ...(group.inside ? [group.inside] : []),
      ]
      return group.settings.map((setting) =>
        entry(
          `${group.address}/${group.inside ?? ''}/${setting}`,
          settingsUrl(group.address),
          setting,
          placeKeys,
          { name: setting, inside: group.inside, shownBy: group.shownBy }
        )
      )
    }),
  ]
}

function findEntries(
  entries: SettingsSearchEntry[],
  query: string
): SettingsSearchEntry[] {
  const terms = query.toLowerCase().split(/\s+/).filter(Boolean)
  if (terms.length === 0) return []
  return entries
    .filter(
      (entry) =>
        terms.some((term) => entry.words.includes(term)) &&
        terms.every((term) => entry.context.includes(term))
    )
    .slice(0, MAX_RESULTS)
}

/**
 * Settings that match what is typed in the search window. Choosing one opens
 * its page and points at the setting.
 */
export function SettingsSearchResults(props: {
  query: string
  /** Pages the search window already lists. */
  listedUrls: ReadonlySet<string>
  onSelect: (open: () => unknown) => void
}) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const entries = useMemo(() => buildEntries(t), [t])
  const results = findEntries(entries, props.query).filter(
    (entry) =>
      entry.target || entry.isOldName || !props.listedUrls.has(entry.url)
  )
  if (results.length === 0) return null

  return (
    <CommandGroup heading={t('Settings')}>
      {results.map((entry) => (
        <CommandItem
          key={entry.id}
          value={`${entry.name} ${entry.id}`}
          // The results are already chosen. The typed text as a keyword keeps
          // the window from filtering them again by its own rules.
          keywords={[props.query]}
          onSelect={() =>
            props.onSelect(() =>
              navigate({
                href: entry.url,
                state: (state) => ({ ...state, setting: entry.target }),
              })
            )
          }
        >
          <div className='flex size-4 items-center justify-center'>
            <ArrowRight className='text-muted-foreground/80 size-2' />
          </div>
          <span className='min-w-0 flex-1 truncate'>{entry.name}</span>
          <span className='text-muted-foreground max-w-[55%] shrink-0 truncate text-xs'>
            {entry.place}
          </span>
        </CommandItem>
      ))}
    </CommandGroup>
  )
}
