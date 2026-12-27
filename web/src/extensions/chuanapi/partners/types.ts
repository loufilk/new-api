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
import type { PartnerContactType, PartnerPlatform } from './catalog'

export type PartnerApplicationStatus =
  | 'submitted'
  | 'reviewing'
  | 'approved'
  | 'rejected'
  | 'cancelled'

export interface PartnerQuote {
  platform: PartnerPlatform
  group: string
  rate: string
  models: string
  description: string
}

export interface PartnerApplicationInput {
  site_name: string
  site_url: string
  contact_type: PartnerContactType
  contact: string
  description: string
  quotes: PartnerQuote[]
}

export interface PartnerApplicationSettings {
  revision: number
  partner_enabled: boolean
  partner_instructions: string
  updated_at: number
  updated_by: number
}

export interface PartnerApplicationEvent {
  id: number
  actor_id: number
  action: string
  from_status: PartnerApplicationStatus
  to_status: PartnerApplicationStatus
  note?: string
  created_at: number
}

export interface PartnerApplication {
  id: number
  user_id: number
  site_name: string
  site_url: string
  contact_type: PartnerContactType
  contact: string
  description: string
  quotes: PartnerQuote[]
  status: PartnerApplicationStatus
  revision: number
  review_note?: string
  reviewed_by: number
  created_at: number
  updated_at: number
  events?: PartnerApplicationEvent[]
}

export interface PartnerApplicationPage {
  items: PartnerApplication[]
  total: number
}
