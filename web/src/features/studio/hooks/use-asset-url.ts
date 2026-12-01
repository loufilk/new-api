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
import { useEffect, useState } from 'react'

import { resolveStudioBlobUrl } from '../stores/asset-store'
import type { StudioAsset } from '../types'

/**
 * Renderable URL for an asset, or null while its blob is being read. Pass
 * `enabled: false` to put the read off, for example while the asset is far
 * off screen.
 */
export function useAssetUrl(
  asset: StudioAsset | null | undefined,
  enabled = true
): string | null {
  const direct = asset?.source.type === 'url' ? asset.source.url : null
  const blobKey = asset?.source.type === 'blob' ? asset.source.blobKey : null
  const [resolved, setResolved] = useState<{
    blobKey: string
    url: string
  } | null>(null)
  // Keyed on the blob, not the asset object: a refreshed asset whose blob is
  // the same does not read it again.
  useEffect(() => {
    if (!enabled || !blobKey) return
    let active = true
    void resolveStudioBlobUrl(blobKey).then((url) => {
      if (active && url) setResolved({ blobKey, url })
    })
    return () => {
      active = false
    }
  }, [enabled, blobKey])
  if (direct) return direct
  return blobKey && resolved?.blobKey === blobKey ? resolved.url : null
}
