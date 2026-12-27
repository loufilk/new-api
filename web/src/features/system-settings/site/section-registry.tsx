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
import type { ReactNode } from 'react'

import {
  SettingsSubsection,
  StableDefaults,
} from '../components/settings-subsection'
import { AccountPoolSection } from '../content/account-pool-section'
import { SystemInfoSection } from '../general/system-info-section'
import {
  parseHeaderNavModules,
  parseSidebarModulesAdmin,
  serializeHeaderNavModules,
  serializeSidebarModulesAdmin,
} from '../maintenance/config'
import { HeaderNavigationSection } from '../maintenance/header-navigation-section'
import { SidebarModulesSection } from '../maintenance/sidebar-modules-section'
import type { SettingsSectionId } from '../pages'
import type { SiteSettings } from '../types'

type SiteSectionId = SettingsSectionId<'site'>

const SITE_CONTENT: Record<
  SiteSectionId,
  (settings: SiteSettings) => ReactNode
> = {
  'system-info': (settings) => (
    <SystemInfoSection
      defaultValues={{
        SystemName: settings.SystemName,
        Logo: settings.Logo,
        Footer: settings.Footer,
        About: settings.About,
        HomePageContent: settings.HomePageContent,
        ServerAddress: settings.ServerAddress,
        TaskPublicAddress: settings.TaskPublicAddress,
        general_setting: {
          docs_link: settings['general_setting.docs_link'],
        },
        legal: {
          user_agreement: settings['legal.user_agreement'],
          privacy_policy: settings['legal.privacy_policy'],
        },
      }}
    />
  ),

  'header-navigation': (settings) => {
    const headerNavConfig = parseHeaderNavModules(settings.HeaderNavModules)
    const headerNavSerialized = serializeHeaderNavModules(headerNavConfig)
    return (
      <HeaderNavigationSection
        config={headerNavConfig}
        initialSerialized={headerNavSerialized}
      />
    )
  },

  'sidebar-modules': (settings) => {
    const sidebarConfig = parseSidebarModulesAdmin(settings.SidebarModulesAdmin)
    const sidebarSerialized = serializeSidebarModulesAdmin(sidebarConfig)
    return (
      <>
        <StableDefaults values={sidebarConfig}>
          {(config) => (
            <SidebarModulesSection
              config={config}
              initialSerialized={sidebarSerialized}
            />
          )}
        </StableDefaults>
        <SettingsSubsection titleKey='pool.title'>
          <AccountPoolSection />
        </SettingsSubsection>
      </>
    )
  },
}

export function getSiteSectionContent(
  sectionId: SiteSectionId,
  settings: SiteSettings
) {
  return SITE_CONTENT[sectionId](settings)
}
