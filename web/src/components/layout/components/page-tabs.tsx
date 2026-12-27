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
import { Link, useRouterState } from '@tanstack/react-router'
import { useMemo } from 'react'

import { useSidebarConfig } from '@/hooks/use-sidebar-config'
import { cn } from '@/lib/utils'

import type { NavGroup } from '../types'

export type PageTab = { title: string; url: string }

/**
 * Sibling pages that share one sidebar entry. Each page keeps its own URL and
 * its own visibility switch; a tab disappears when its module is turned off.
 */
export function PageTabs(props: {
  label: string
  tabs: PageTab[]
  className?: string
}) {
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  const groups = useMemo<NavGroup[]>(
    () => [{ title: props.label, items: props.tabs }],
    [props.label, props.tabs]
  )
  const visible = (useSidebarConfig(groups)[0]?.items ?? []).filter(
    (item): item is PageTab => 'url' in item && typeof item.url === 'string'
  )
  if (visible.length < 2) return null
  return (
    <nav
      aria-label={props.label}
      className={cn(
        'bg-foreground/[0.055] dark:bg-foreground/[0.08] inline-flex h-9 w-fit max-w-full shrink-0 items-center gap-0.5 overflow-x-auto rounded-xl p-[3px]',
        props.className
      )}
    >
      {visible.map((tab) => {
        const active = pathname === tab.url
        return (
          <Link
            key={tab.url}
            to={tab.url}
            aria-current={active ? 'page' : undefined}
            className={cn(
              'focus-visible:ring-ring/50 flex h-full items-center rounded-[0.55rem] px-3.5 text-sm font-medium whitespace-nowrap transition-colors outline-none focus-visible:ring-2',
              active
                ? 'bg-card dark:bg-foreground/[0.14] text-foreground shadow-[0_0_0_0.5px_oklch(0.21_0.006_70/6%),0_1px_3px_oklch(0.21_0.006_70/12%)]'
                : 'text-foreground/65 hover:text-foreground'
            )}
          >
            {tab.title}
          </Link>
        )
      })}
    </nav>
  )
}
