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
import type { SettingsSectionId } from '../pages'
import { RateLimitSection } from '../request-limits/rate-limit-section'
import { SSRFSection } from '../request-limits/ssrf-section'
import { TokenLimitSection } from '../request-limits/token-limit-section'
import type { SecuritySettings } from '../types'

type SecuritySectionId = SettingsSectionId<'security'>

const SECURITY_CONTENT: Record<
  SecuritySectionId,
  (settings: SecuritySettings) => ReactNode
> = {
  'rate-limit': (settings) => (
    <>
      <StableDefaults
        values={{
          ModelRequestRateLimitEnabled: settings.ModelRequestRateLimitEnabled,
          ModelRequestRateLimitCount: settings.ModelRequestRateLimitCount,
          ModelRequestRateLimitSuccessCount:
            settings.ModelRequestRateLimitSuccessCount,
          ModelRequestRateLimitDurationMinutes:
            settings.ModelRequestRateLimitDurationMinutes,
          ModelRequestRateLimitGroup: settings.ModelRequestRateLimitGroup,
        }}
      >
        {(values) => <RateLimitSection defaultValues={values} />}
      </StableDefaults>
      <SettingsSubsection titleKey='Token Limits'>
        <StableDefaults
          values={{
            'token_setting.max_user_tokens':
              settings['token_setting.max_user_tokens'],
          }}
        >
          {(values) => <TokenLimitSection defaultValues={values} />}
        </StableDefaults>
      </SettingsSubsection>
    </>
  ),

  ssrf: (settings) => (
    <SSRFSection
      defaultValues={{
        'fetch_setting.enable_ssrf_protection':
          settings['fetch_setting.enable_ssrf_protection'],
        'fetch_setting.allow_private_ip':
          settings['fetch_setting.allow_private_ip'],
        'fetch_setting.domain_filter_mode':
          settings['fetch_setting.domain_filter_mode'],
        'fetch_setting.ip_filter_mode':
          settings['fetch_setting.ip_filter_mode'],
        'fetch_setting.domain_list': settings['fetch_setting.domain_list'],
        'fetch_setting.ip_list': settings['fetch_setting.ip_list'],
        'fetch_setting.allowed_ports': settings['fetch_setting.allowed_ports'],
        'fetch_setting.apply_ip_filter_for_domain':
          settings['fetch_setting.apply_ip_filter_for_domain'],
      }}
    />
  ),
}

export function getSecuritySectionContent(
  sectionId: SecuritySectionId,
  settings: SecuritySettings
) {
  return SECURITY_CONTENT[sectionId](settings)
}
