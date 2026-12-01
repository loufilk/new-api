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
import type { StudioSection } from './types'

/** Step-by-step "玩法说明" per page. Values are i18n keys. */
export const STUDIO_GUIDES: Partial<Record<StudioSection, string[]>> = {
  image: [
    'Choose Generate, Edit or Upscale',
    'Enter a prompt or upload an image',
    'Choose a model and a size',
    'Review the results',
  ],
  video: [
    'Choose Text, Image or First and last frame',
    'Upload reference images',
    'Set the duration and the aspect ratio',
    'Follow progress in Tasks',
  ],
  canvas: [
    'Create nodes',
    'Connect nodes',
    'Select a node and generate',
    'Drag and zoom the canvas',
    'Changes are saved automatically',
  ],
  templates: [
    'Browse the categories',
    'Check the parameters',
    'Click Remake',
    'Change the content, then generate',
  ],
}

/** Camera vocabulary offered under the video prompt. Values are i18n keys. */
export const STUDIO_CAMERA_TERMS = [
  'push in',
  'pull out',
  'orbit',
  'tracking shot',
  'overhead shot',
  'slow motion',
]

/**
 * Destinations outside the studio. They are main-site routes today; change
 * them here if the studio moves to its own domain.
 */
export const STUDIO_MAIN_SITE = {
  home: '/dashboard',
  wallet: '/wallet',
  profile: '/profile',
  usage: '/usage-logs',
  security: '/security',
  help: '/help',
  support: '/support',
  /** No dedicated enterprise page exists yet; enquiries go to support. */
  enterprise: '/support',
} as const

/**
 * A template category is listed once it holds this many templates. The
 * product spec marks the threshold as a suggestion pending confirmation.
 */
export const STUDIO_TEMPLATE_CATEGORY_MIN = 4

/** Days an item stays in the recycle bin. null: the rule is not decided yet. */
export const STUDIO_TRASH_RETENTION_DAYS: number | null = null

/** Studio release notes shown as the home announcement and under "更新记录". */
export const STUDIO_RELEASES: { id: string; date: string; title: string }[] = [
  {
    id: 'studio-a01',
    date: '2026-11-29',
    title:
      'Wanchuan Studio is live: images, videos, canvases, templates and assets in one place.',
  },
]
