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
import type {
  MarketGroupCatalog,
  PricingData,
  PublishedModelLine,
  PublishedModelLinesResponse,
} from '../types'

export function parsePublicTierStamp(value: unknown) {
  return typeof value === 'string' && /^[0-9a-f]{64}$/.test(value)
    ? value
    : undefined
}

function isPublishedLine(line: PublishedModelLine) {
  return (
    line &&
    typeof line.id === 'string' &&
    /^line-[0-9a-f]{32}$/.test(line.id) &&
    typeof line.label === 'string' &&
    !!line.label.trim() &&
    Number.isFinite(line.ratio) &&
    line.ratio >= 0 &&
    (line.badges === undefined ||
      (Array.isArray(line.badges) &&
        line.badges.every((badge) => typeof badge === 'string')))
  )
}

// A malformed success payload cannot certify a matching pricing generation.
export function isPublicLinesSnapshot(value: PublishedModelLinesResponse) {
  return (
    value?.success === true &&
    (value.public_tier_stamp === undefined ||
      !!parsePublicTierStamp(value.public_tier_stamp)) &&
    Array.isArray(value.public_lines) &&
    value.public_lines.every(isPublishedLine) &&
    Array.isArray(value.models) &&
    value.models.every(
      (entry) =>
        entry &&
        typeof entry.model_name === 'string' &&
        Array.isArray(entry.public_line_ids) &&
        entry.public_line_ids.every((id: unknown) => typeof id === 'string') &&
        entry.supported_endpoint_types_by_public_line &&
        typeof entry.supported_endpoint_types_by_public_line === 'object' &&
        !Array.isArray(entry.supported_endpoint_types_by_public_line) &&
        Object.values(entry.supported_endpoint_types_by_public_line).every(
          (kinds: unknown) =>
            Array.isArray(kinds) &&
            kinds.every((kind: unknown) => typeof kind === 'string')
        )
    )
  )
}

// Merge only the line IDs which have explicit, non-empty capabilities for this
// public model. Base price tiers are preserved even if the overlay fails.
export function mergePublishedModelLines(
  data: PricingData,
  overlay?: PublishedModelLinesResponse
): PricingData {
  // Legacy pairs work unchanged. A one-sided rollout may still show the
  // anonymous tiers, but never combine line names with an unverified base.
  if (
    !overlay ||
    data.public_tier_stamp !== overlay.public_tier_stamp ||
    !Array.isArray(overlay.public_lines) ||
    !Array.isArray(overlay.models)
  ) {
    return data
  }

  const lines = new Map(
    overlay.public_lines
      .filter(isPublishedLine)
      .map((line) => [line.id, line] as const)
  )
  const membership = new Map(overlay.models.map((model) => [model.model_name, model]))
  const groupCatalog: MarketGroupCatalog = {}
  const groupRatio = { ...data.group_ratio }
  const usableGroup = { ...data.usable_group }
  const rows = data.data.map((model) => {
    const support = membership.get(model.model_name)
    const capabilities: Record<string, string[]> = {}
    for (const id of support?.public_line_ids ?? []) {
      const line = lines.get(id)
      const kinds = support?.supported_endpoint_types_by_public_line?.[id]
      if (!line || !kinds?.length) continue
      capabilities[id] = kinds
      groupRatio[id] = line.ratio
      usableGroup[id] = { desc: line.label, ratio: line.ratio }
      groupCatalog[id] = {
        label: line.label,
        badges: line.badges,
        sort_order: line.sort_order,
        public_line: line,
      }
    }
    const publicLineIDs = Object.keys(capabilities)
    if (!publicLineIDs.length) return model
    return {
      ...model,
      enable_groups: [...publicLineIDs, ...model.enable_groups],
      supported_endpoint_types_by_group: {
        ...model.supported_endpoint_types_by_group,
        ...capabilities,
      },
    }
  })
  return {
    ...data,
    data: rows,
    group_catalog: groupCatalog,
    group_ratio: groupRatio,
    usable_group: usableGroup,
  }
}
