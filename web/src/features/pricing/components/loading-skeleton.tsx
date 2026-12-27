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
import { Skeleton } from '@/components/ui/skeleton'

import { VIEW_MODES, type ViewMode } from '../constants'

function CardSkeleton() {
  return (
    <div className='bg-card flex flex-col gap-3 rounded-xl border p-4'>
      <div className='flex items-start gap-3'>
        <Skeleton className='size-10 shrink-0 rounded-lg' />
        <Skeleton className='mt-2 h-5 min-w-0 flex-1' />
        <Skeleton className='mt-1 h-8 w-24 shrink-0' />
      </div>
      <Skeleton className='h-4 w-3/4' />
      <div className='space-y-2.5 py-1'>
        <Skeleton className='h-3.5 w-full' />
        <Skeleton className='h-3.5 w-full' />
        <Skeleton className='h-3.5 w-2/3' />
      </div>
      <Skeleton className='h-3.5 w-1/2' />
    </div>
  )
}

export function LoadingSkeleton(props: { viewMode?: ViewMode }) {
  return (
    <div aria-busy='true' className='space-y-4'>
      <div className='flex items-center gap-3'>
        <Skeleton className='h-7 w-28' />
        <Skeleton className='h-9 w-16' />
      </div>
      <Skeleton className='h-16 w-full rounded-xl' />
      <div className='grid items-start gap-4 xl:grid-cols-[18rem_minmax(0,1fr)]'>
        <div className='bg-card hidden space-y-3 rounded-xl border p-4 xl:block'>
          {Array.from({ length: 14 }, (_, index) => (
            <div key={index} className='flex items-center justify-between'>
              <Skeleton className='h-4 w-32' />
              <Skeleton className='h-5 w-10' />
            </div>
          ))}
        </div>
        <div className='@container/market min-w-0 space-y-4'>
          <Skeleton className='h-15 w-full rounded-xl' />
          {props.viewMode === VIEW_MODES.TABLE ? (
            <div className='bg-card overflow-hidden rounded-xl border'>
              {Array.from({ length: 10 }, (_, index) => (
                <div
                  key={index}
                  className='flex gap-4 border-b p-4 last:border-0'
                >
                  <Skeleton className='h-5 w-40 max-w-full' />
                  <Skeleton className='h-5 flex-1' />
                  <Skeleton className='h-5 w-20' />
                </div>
              ))}
            </div>
          ) : (
            <div className='grid grid-cols-1 gap-3 @2xl/market:grid-cols-2 @5xl/market:grid-cols-3'>
              {Array.from({ length: 9 }, (_, index) => (
                <CardSkeleton key={index} />
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
