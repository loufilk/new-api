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
import type { ImageEditTool } from '../../stores/draft-store'

/** Chip labels of the edit tools. Values are i18n keys. */
export const EDIT_TOOL_LABELS: Record<ImageEditTool, string> = {
  inpaint: 'Inpaint',
  outpaint: 'Expand image',
  'remove-background': 'Remove background',
  erase: 'Erase',
}

/**
 * Instructions sent when the user leaves the request empty. They are model
 * input, not interface text, so they are not translated.
 */
const DEFAULT_EDIT_PROMPTS: Record<ImageEditTool, string> = {
  inpaint: '',
  outpaint:
    'Extend the picture into the transparent area so that it continues the original scene naturally. Keep the original part unchanged.',
  'remove-background':
    'Remove the background and keep the main subject unchanged on a transparent background.',
  erase:
    'Remove everything inside the masked area and fill it so that it blends naturally with the surroundings.',
}

/** The request to send for a tool: the user's text, else the tool's default. */
export function editPromptFor(tool: ImageEditTool, typed: string): string {
  if (tool === 'remove-background') return DEFAULT_EDIT_PROMPTS[tool]
  return typed.trim() || DEFAULT_EDIT_PROMPTS[tool]
}

export function upscalePromptFor(factor: number): string {
  return `Upscale this image ${factor}x. Add fine detail and keep the content, composition and colors unchanged.`
}
