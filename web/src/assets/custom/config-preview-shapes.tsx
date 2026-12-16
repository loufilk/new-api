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

// The compact and full previews place the same chart beside different content widths.
export function LayoutDashboard({ compact = false }: { compact?: boolean }) {
  const x = compact ? 14.93 : 5.84
  return (
    <>
      <path
        fill='none'
        opacity={0.75}
        strokeLinecap='round'
        strokeMiterlimit={10}
        strokeWidth='3px'
        d={compact ? 'M15.81 14.49L22.89 14.49' : 'M6.85 14.49L15.02 14.49'}
      />
      <rect
        x={x}
        y={18.39}
        width={compact ? 22.19 : 25.6}
        height={2.73}
        rx={0.64}
        ry={0.64}
        opacity={0.5}
        strokeLinecap='round'
        strokeMiterlimit={10}
      />
      <rect
        x={x}
        y={5.89}
        width={compact ? 59.16 : 68.26}
        height={2.73}
        rx={0.64}
        ry={0.64}
        opacity={0.9}
        strokeLinecap='round'
        strokeMiterlimit={10}
      />
      <rect
        x={x}
        y={24.22}
        width={compact ? 32.68 : 37.71}
        height={19.95}
        rx={2.11}
        ry={2.11}
        opacity={0.4}
        strokeLinecap='round'
        strokeMiterlimit={10}
      />
      <LayoutBars />
      <g opacity={0.5}>
        <circle cx={62.16} cy={18.63} r={7.5} />
        <path d='M62.16 11.63c3.86 0 7 3.14 7 7s-3.14 7-7 7-7-3.14-7-7 3.14-7 7-7m0-1c-4.42 0-8 3.58-8 8s3.58 8 8 8 8-3.58 8-8-3.58-8-8-8z' />
      </g>
      <g opacity={0.74}>
        <path d='M63.04 18.13l3.38-5.67c.93.64 1.7 1.48 2.26 2.47.56.98.89 2.08.96 3.21h-6.6z' />
        <path d='M66.57 13.19a6.977 6.977 0 012.52 4.44h-5.17l2.65-4.44m-.31-1.43l-4.1 6.87h8c0-1.39-.36-2.75-1.04-3.95a8.007 8.007 0 00-2.86-2.92z' />
      </g>
    </>
  )
}

// The default sidebar shifts each bar slightly differently in the original artwork.
export function LayoutBars({ sidebar = false }: { sidebar?: boolean }) {
  return (
    <g strokeLinecap='round' strokeMiterlimit={10}>
      <rect
        x={sidebar ? 61.06 : 59.05}
        y={38.15}
        width={2.01}
        height={3.42}
        rx={0.33}
        ry={0.33}
        opacity={0.32}
      />
      <rect
        x={sidebar ? 56.78 : 54.78}
        y={34.99}
        width={2.01}
        height={6.58}
        rx={0.33}
        ry={0.33}
        opacity={0.44}
      />
      <rect
        x={sidebar ? 65.17 : 63.17}
        y={32.86}
        width={2.01}
        height={8.7}
        rx={0.33}
        ry={0.33}
        opacity={0.53}
      />
      <rect
        x={sidebar ? 69.55 : 67.54}
        y={29.17}
        width={2.01}
        height={12.4}
        rx={0.33}
        ry={0.33}
        opacity={0.66}
      />
    </g>
  )
}

// Only the system preview suppresses the inherited stroke.
export function ThemeBars({ system = false }: { system?: boolean }) {
  const stroke = system ? { stroke: 'none' } : undefined
  return (
    <>
      <rect
        x={33.36}
        y={19.73}
        width={2.75}
        height={3.42}
        rx={0.33}
        ry={0.33}
        opacity={system ? 0.31 : 0.32}
        {...stroke}
      />
      <rect
        x={29.64}
        y={16.57}
        width={2.75}
        height={6.58}
        rx={0.33}
        ry={0.33}
        opacity={system ? 0.4 : 0.44}
        {...stroke}
      />
      <rect
        x={37.16}
        y={14.44}
        width={2.75}
        height={8.7}
        rx={0.33}
        ry={0.33}
        opacity={system ? 0.26 : 0.53}
        {...stroke}
      />
      <rect
        x={41.19}
        y={10.75}
        width={2.75}
        height={12.4}
        rx={0.33}
        ry={0.33}
        opacity={system ? 0.37 : 0.53}
        {...stroke}
      />
    </>
  )
}

// Direction and sidebar previews share the same navigation; inset has its own offsets.
export function SidebarNavigation({ inset = false }: { inset?: boolean }) {
  return (
    <>
      <path
        fill='none'
        opacity={0.72}
        strokeLinecap='round'
        strokeMiterlimit={10}
        strokeWidth='2px'
        d={inset ? 'M5.08 17.05L17.31 17.05' : 'M5.56 14.88L17.78 14.88'}
      />
      <path
        fill='none'
        opacity={0.48}
        strokeLinecap='round'
        strokeMiterlimit={10}
        strokeWidth='2px'
        d={inset ? 'M5.08 24.25L15.6 24.25' : 'M5.56 22.09L16.08 22.09'}
      />
      <path
        fill='none'
        opacity={0.55}
        strokeLinecap='round'
        strokeMiterlimit={10}
        strokeWidth='2px'
        d={inset ? 'M5.08 20.54L14.46 20.54' : 'M5.56 18.38L14.93 18.38'}
      />
      <g strokeLinecap='round' strokeMiterlimit={10}>
        <circle
          cx={inset ? 7.04 : 7.51}
          cy={inset ? 9.57 : 7.4}
          r={2.54}
          opacity={0.8}
        />
        <path
          fill='none'
          opacity={0.8}
          strokeWidth='2px'
          d={inset ? 'M11.59 8.3L17.31 8.3' : 'M12.06 6.14L17.78 6.14'}
        />
        <path
          fill='none'
          opacity={0.6}
          d={inset ? 'M11.38 10.95L16.44 10.95' : 'M11.85 8.79L16.91 8.79'}
        />
      </g>
    </>
  )
}
