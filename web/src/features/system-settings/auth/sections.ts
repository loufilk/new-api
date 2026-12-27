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
    { id: 'basic-auth', titleKey: 'Basic Authentication' },
    { id: 'oauth', titleKey: 'OAuth Integrations' },
    { id: 'passkey', titleKey: 'Passkey Authentication' },
    { id: 'canvas', titleKey: 'Canvas subsite' },
  ],
  defaultSection: 'basic-auth',
  basePath: '/system-settings/auth',
})

export type AuthSectionId = (typeof sections)['defaultSection']

export const AUTH_SECTION_IDS = sections.sectionIds
export const AUTH_DEFAULT_SECTION = sections.defaultSection
export const getAuthSectionNavItems = sections.getSectionNavItems
export const getAuthSectionMeta = sections.getSectionMeta
