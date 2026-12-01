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
import { Sparkles } from 'lucide-react'

import { cn } from '@/lib/utils'

import type { StudioTemplate } from '../../types'
import { STUDIO_TEMPLATE_CATEGORIES } from '../categories'

/** Generated cover: the template's two colours and its category icon. */
export function TemplateCover(props: {
  template: StudioTemplate
  className?: string
}) {
  const Icon =
    STUDIO_TEMPLATE_CATEGORIES.find(
      (category) => category.value === props.template.category
    )?.icon ?? Sparkles
  return (
    <div
      aria-hidden='true'
      className={cn('flex items-center justify-center', props.className)}
      style={{
        backgroundImage: `linear-gradient(135deg, ${props.template.cover[0]}, ${props.template.cover[1]})`,
      }}
    >
      <Icon className='size-10 text-white drop-shadow-sm' />
    </div>
  )
}
