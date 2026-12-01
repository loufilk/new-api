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
import type { StudioTemplate } from '../types'
import { CANVAS_TEMPLATES } from './data-canvas'
import { IMAGE_TEMPLATES } from './data-image'
import { VIDEO_TEMPLATES } from './data-video'

/** Official templates. The first release ships no user-made templates. */
export const STUDIO_TEMPLATES: StudioTemplate[] = [
  ...IMAGE_TEMPLATES,
  ...VIDEO_TEMPLATES,
  ...CANVAS_TEMPLATES,
]
