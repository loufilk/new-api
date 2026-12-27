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

/**
 * Names and addresses of the sections of a settings area. The sidebar and the
 * routes read this list, so it must never import what a section displays:
 * that would put every settings form into the first download of each visitor.
 */
export function createSectionList<const SectionId extends string>(config: {
  sections: readonly { id: SectionId; titleKey: string }[]
  defaultSection: NoInfer<SectionId>
  basePath: string
}) {
  const { sections, defaultSection, basePath } = config

  return {
    sectionIds: sections.map((section) => section.id),
    defaultSection: defaultSection as SectionId,
    getSectionNavItems(
      t: TFunction,
      badges?: Partial<Record<SectionId, string>>
    ) {
      return sections.map((section) => ({
        title: t(section.titleKey),
        url: `${basePath}/${section.id}`,
        badge: badges?.[section.id],
      }))
    },
    getSectionMeta(sectionId: SectionId) {
      return (
        sections.find((section) => section.id === sectionId) ?? sections[0]
      )
    },
  }
}
