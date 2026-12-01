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
import { Music } from 'lucide-react'

import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'

import { useAssetUrl } from '../hooks/use-asset-url'
import type { StudioAsset } from '../types'

type AssetMediaProps = {
  asset: StudioAsset
  className?: string
  /** Show player controls for video and audio. */
  controls?: boolean
  fit?: 'cover' | 'contain'
}

export function AssetMedia(props: AssetMediaProps) {
  const url = useAssetUrl(props.asset)
  const fit = props.fit === 'contain' ? 'object-contain' : 'object-cover'
  if (!url) return <Skeleton className={cn('size-full', props.className)} />
  if (props.asset.mediaType === 'image') {
    return (
      <img
        src={url}
        alt={props.asset.name}
        loading='lazy'
        className={cn('size-full', fit, props.className)}
      />
    )
  }
  if (props.asset.mediaType === 'video') {
    return (
      <video
        src={url}
        aria-label={props.asset.name}
        controls={props.controls}
        preload='metadata'
        playsInline
        muted={!props.controls}
        className={cn('size-full bg-black', fit, props.className)}
      />
    )
  }
  return (
    <div
      className={cn(
        'bg-muted flex size-full flex-col items-center justify-center gap-2 p-3',
        props.className
      )}
    >
      <Music className='text-muted-foreground size-6' aria-hidden='true' />
      {props.controls ? (
        <audio
          src={url}
          controls
          aria-label={props.asset.name}
          className='w-full'
        />
      ) : null}
    </div>
  )
}
