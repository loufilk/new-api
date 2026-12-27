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

import type { SettingsSectionId } from '../pages'
import { ChannelHealthSection } from './channel-health-section'
import type { RequestPolicySettings } from './defaults'
import { RequestChecksSection } from './request-checks-section'
import { RoutingPolicySection } from './routing-section'

type PolicySectionId = SettingsSectionId<'request-policies'>

const POLICY_CONTENT: Record<
  PolicySectionId,
  (settings: RequestPolicySettings) => ReactNode
> = {
  filtering: (settings) => (
    <RequestChecksSection
      defaultValues={{
        CheckSensitiveEnabled: settings.CheckSensitiveEnabled,
        CheckSensitiveOnPromptEnabled: settings.CheckSensitiveOnPromptEnabled,
        SensitiveWords: settings.SensitiveWords,
        SensitiveCheckExemptGroups: settings.SensitiveCheckExemptGroups,
      }}
    />
  ),

  routing: () => <RoutingPolicySection />,

  health: (settings) => <ChannelHealthSection defaultValues={settings} />,
}

export function getPolicySectionContent(
  sectionId: PolicySectionId,
  settings: RequestPolicySettings
) {
  return POLICY_CONTENT[sectionId](settings)
}
