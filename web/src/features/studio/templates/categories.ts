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
  BookOpen,
  Camera,
  Clapperboard,
  Hexagon,
  type LucideIcon,
  Megaphone,
  Palette,
  ShoppingBag,
} from 'lucide-react'

import type { StudioTemplateCategory } from '../types'

/** Use categories in display order. `label` is an i18n key. */
export const STUDIO_TEMPLATE_CATEGORIES: {
  value: StudioTemplateCategory
  label: string
  icon: LucideIcon
}[] = [
  { value: 'ecommerce', label: 'E-commerce products', icon: ShoppingBag },
  { value: 'marketing', label: 'Marketing posters', icon: Megaphone },
  { value: 'drama', label: 'Short dramas and comics', icon: Clapperboard },
  { value: 'anime', label: 'Anime and illustration', icon: Palette },
  { value: 'photography', label: 'Photography and portraits', icon: Camera },
  { value: 'logo', label: 'Brand logos', icon: Hexagon },
  { value: 'education', label: 'Explainers', icon: BookOpen },
]
