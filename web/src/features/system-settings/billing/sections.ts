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
    { id: 'speed', titleKey: 'Speed billing status' },
    { id: 'quota', titleKey: 'Quota Settings' },
    { id: 'currency', titleKey: 'Currency & Display' },
    { id: 'model-pricing', titleKey: 'Model Pricing' },
    { id: 'group-pricing', titleKey: 'Groups' },
    { id: 'payment', titleKey: 'Payment Gateway' },
    { id: 'new-user-benefit', titleKey: 'New user recharge benefit' },
    { id: 'checkin', titleKey: 'Check-in Rewards' },
  ],
  defaultSection: 'quota',
  basePath: '/system-settings/billing',
})

export type BillingSectionId = (typeof sections)['defaultSection']

export const BILLING_SECTION_IDS = sections.sectionIds
export const BILLING_DEFAULT_SECTION = sections.defaultSection
export const getBillingSectionNavItems = sections.getSectionNavItems
export const getBillingSectionMeta = sections.getSectionMeta
