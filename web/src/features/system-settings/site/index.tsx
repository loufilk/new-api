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
import { SettingsArea } from '../components/settings-area'
import type { SettingsSectionId } from '../pages'
import type { SiteSettings } from '../types'
import { getSiteSectionContent } from './section-registry'

const defaultSiteSettings: SiteSettings = {
  SystemName: 'New API',
  Logo: '',
  Footer: '',
  About: '',
  HomePageContent: '',
  ServerAddress: '',
  TaskPublicAddress: '',
  'general_setting.docs_link': '',
  'legal.user_agreement': '',
  'legal.privacy_policy': '',
  HeaderNavModules: '',
  SidebarModulesAdmin: '',
}

export function SiteSettings(props: { section: string }) {
  return (
    <SettingsArea defaultSettings={defaultSiteSettings}>
      {(settings) =>
        getSiteSectionContent(
          props.section as SettingsSectionId<'site'>,
          settings
        )
      }
    </SettingsArea>
  )
}
