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

import { SettingsSubsection } from '../components/settings-subsection'
import { NoticeSection } from '../maintenance/notice-section'
import type { SettingsSectionId } from '../pages'
import type { ContentSettings } from '../types'
import { AnnouncementsSection } from './announcements-section'
import { ApiInfoSection } from './api-info-section'
import { DrawingSettingsSection } from './drawing-settings-section'
import { FAQSection } from './faq-section'
import { UptimeKumaSection } from './uptime-kuma-section'

type ContentSectionId = SettingsSectionId<'content'>

const CONTENT_CONTENT: Record<
  ContentSectionId,
  (settings: ContentSettings) => ReactNode
> = {
  announcements: (settings) => (
    <>
      <AnnouncementsSection
        enabled={settings['console_setting.announcements_enabled']}
        data={settings['console_setting.announcements']}
      />
      <SettingsSubsection titleKey='Pinned announcement'>
        <NoticeSection defaultValue={settings.Notice ?? ''} />
      </SettingsSubsection>
    </>
  ),

  'api-info': (settings) => (
    <ApiInfoSection
      enabled={settings['console_setting.api_info_enabled']}
      data={settings['console_setting.api_info']}
    />
  ),

  faq: (settings) => (
    <FAQSection
      enabled={settings['console_setting.faq_enabled']}
      data={settings['console_setting.faq']}
    />
  ),

  'uptime-kuma': (settings) => (
    <UptimeKumaSection
      enabled={settings['console_setting.uptime_kuma_enabled']}
      data={settings['console_setting.uptime_kuma_groups']}
    />
  ),

  drawing: (settings) => (
    <DrawingSettingsSection
      defaultValues={{
        DrawingEnabled: settings.DrawingEnabled,
        MjNotifyEnabled: settings.MjNotifyEnabled,
        MjAccountFilterEnabled: settings.MjAccountFilterEnabled,
        MjForwardUrlEnabled: settings.MjForwardUrlEnabled,
        MjModeClearEnabled: settings.MjModeClearEnabled,
        MjActionCheckSuccessEnabled: settings.MjActionCheckSuccessEnabled,
      }}
    />
  ),
}

export function getContentSectionContent(
  sectionId: ContentSectionId,
  settings: ContentSettings
) {
  return CONTENT_CONTENT[sectionId](settings)
}
