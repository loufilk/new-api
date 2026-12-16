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
import type { SVGProps } from 'react'

import { LayoutDashboard } from './config-preview-shapes'

export function IconLayoutCompact(props: SVGProps<SVGSVGElement>) {
  return (
    <svg
      data-name='icon-layout-compact'
      xmlns='http://www.w3.org/2000/svg'
      viewBox='0 0 79.86 51.14'
      {...props}
    >
      <rect
        x={5.84}
        y={5.2}
        width={4}
        height={40}
        rx={2}
        ry={2}
        strokeLinecap='round'
        strokeMiterlimit={10}
      />
      <g stroke='#fff' strokeLinecap='round' strokeMiterlimit={10}>
        <path
          fill='none'
          opacity={0.66}
          strokeWidth='2px'
          d='M7.26 11.56L8.37 11.56'
        />
        <path
          fill='none'
          opacity={0.51}
          strokeWidth='2px'
          d='M7.26 14.49L8.37 14.49'
        />
        <path
          fill='none'
          opacity={0.52}
          strokeWidth='2px'
          d='M7.26 17.39L8.37 17.39'
        />
        <circle cx={7.81} cy={7.25} r={1.16} fill='#fff' opacity={0.8} />
      </g>
      <LayoutDashboard compact />
    </svg>
  )
}
