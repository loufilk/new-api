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
import type { TFunction } from 'i18next'

import type { PricingModel } from '../types'

const CAPABILITY_LABELS: Record<string, string> = {
  vision: 'Reads images',
  reasoning: 'Deep reasoning',
  tools: 'Tool use',
  function_calling: 'Tool use',
  files: 'Reads files',
  web_search: 'Web search',
}

function formatContextLength(tokens: number, t: TFunction): string {
  if (tokens >= 1_000_000) {
    return t('{{count}}M context', {
      count: Number((tokens / 1_000_000).toFixed(1)),
      wan: Math.round(tokens / 10_000),
    })
  }
  return t('{{count}}K context', { count: Math.round(tokens / 1000) })
}

/** One line built only from catalog metadata, for models without a description. */
export function modelFacts(model: PricingModel, t: TFunction): string {
  const facts: string[] = []
  if (model.context_length && model.context_length >= 1000) {
    facts.push(formatContextLength(model.context_length, t))
  }
  const outputs = model.output_modalities ?? []
  if (outputs.includes('image')) facts.push(t('Creates images'))
  if (outputs.includes('video')) facts.push(t('Creates video'))
  if (outputs.includes('audio')) facts.push(t('Creates audio'))
  const labels = new Set<string>()
  for (const capability of model.capabilities ?? []) {
    const label = CAPABILITY_LABELS[capability]
    if (label) labels.add(label)
  }
  for (const label of labels) facts.push(t(label))
  return facts.slice(0, 4).join(' · ')
}
