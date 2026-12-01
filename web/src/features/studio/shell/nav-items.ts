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
import {
  Clapperboard,
  FolderOpen,
  Home,
  Image,
  LayoutTemplate,
  type LucideIcon,
  Workflow,
} from 'lucide-react'

import type { StudioSection } from '../types'

export type StudioNavItem = {
  section: StudioSection
  /** i18n key; the Chinese labels are two characters each. */
  label: string
  to:
    | '/studio'
    | '/studio/image'
    | '/studio/video'
    | '/studio/canvas'
    | '/studio/templates'
    | '/studio/assets'
  icon: LucideIcon
}

export const STUDIO_NAV_ITEMS: StudioNavItem[] = [
  { section: 'home', label: 'Studio home', to: '/studio', icon: Home },
  { section: 'image', label: 'Image', to: '/studio/image', icon: Image },
  { section: 'video', label: 'Video', to: '/studio/video', icon: Clapperboard },
  { section: 'canvas', label: 'Canvas', to: '/studio/canvas', icon: Workflow },
  {
    section: 'templates',
    label: 'Templates',
    to: '/studio/templates',
    icon: LayoutTemplate,
  },
  {
    section: 'assets',
    label: 'Assets',
    to: '/studio/assets',
    icon: FolderOpen,
  },
]

export function studioSectionFromPath(pathname: string): StudioSection {
  const segment = pathname.replace(/^\/studio\/?/, '').split('/')[0]
  const match = STUDIO_NAV_ITEMS.find((item) => item.section === segment)
  return match?.section ?? 'home'
}
