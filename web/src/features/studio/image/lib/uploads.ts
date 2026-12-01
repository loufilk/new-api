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
  IMAGE_REFERENCE_ALLOWED_MIME,
  IMAGE_REFERENCE_MAX_TOTAL_BYTES,
} from '@/features/image-generation/constants'
import { getReferenceImageMimeType } from '@/features/image-generation/lib/reference-validation'

export const IMAGE_UPLOAD_ACCEPT = 'image/png,image/jpeg,image/webp'

/** i18n key explaining why a source image cannot be used, or null. */
export function sourceImageError(file: {
  name: string
  type: string
  size: number
}): string | null {
  const mime = getReferenceImageMimeType(file)
  if (!(IMAGE_REFERENCE_ALLOWED_MIME as readonly string[]).includes(mime)) {
    return 'Only PNG, JPEG, or WebP images are supported'
  }
  if (file.size > IMAGE_REFERENCE_MAX_TOTAL_BYTES) {
    return 'The image must not exceed 15MB'
  }
  return null
}
