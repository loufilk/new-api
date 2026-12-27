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
import { createSectionList } from '../utils/section-list'

const sections = createSectionList({
  sections: [
    { id: 'behavior', titleKey: 'System Behavior' },
    { id: 'statistics', titleKey: 'Data Dashboard' },
    { id: 'email', titleKey: 'Email & Notifications' },
    { id: 'worker', titleKey: 'Worker Proxy' },
    { id: 'logs', titleKey: 'Log Maintenance' },
    { id: 'performance', titleKey: 'Performance' },
  ],
  defaultSection: 'behavior',
  basePath: '/system-settings/operations',
})

export type OperationsSectionId = (typeof sections)['defaultSection']

export const OPERATIONS_SECTION_IDS = sections.sectionIds
export const OPERATIONS_DEFAULT_SECTION = sections.defaultSection
export const getOperationsSectionNavItems = sections.getSectionNavItems
export const getOperationsSectionMeta = sections.getSectionMeta
