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

import { extensionPaymentSettingsSection } from '@/extensions'
import { parseCurrencyDisplayType } from '@/lib/currency'

import { CheckinSettingsSection } from '../general/checkin-settings-section'
import { InvitationSettingsSection } from '../general/invitation-settings-section'
import { PricingSection } from '../general/pricing-section'
import { QuotaSettingsSection } from '../general/quota-settings-section'
import type { SettingsSectionId } from '../pages'
import type { BillingSettings } from '../types'

type BillingSectionId = SettingsSectionId<'billing'>

const BILLING_CONTENT: Record<
  BillingSectionId,
  (settings: BillingSettings) => ReactNode
> = {
  invitation: (settings) => (
    <InvitationSettingsSection
      defaultValues={{
        AffiliateRewardEnabled: settings.AffiliateRewardEnabled ?? false,
        AffiliateRewardRate: settings.AffiliateRewardRate ?? 0.05,
      }}
    />
  ),

  quota: (settings) => (
    <QuotaSettingsSection
      defaultValues={{
        TopUpLink: settings.TopUpLink,
        quota_setting: {
          trust_quota_usd: settings['quota_setting.trust_quota_usd'],
          pre_consume_multiplier:
            settings['quota_setting.pre_consume_multiplier'],
          enable_free_model_pre_consume:
            settings['quota_setting.enable_free_model_pre_consume'],
        },
      }}
    />
  ),

  currency: (settings) => (
    <PricingSection
      defaultValues={{
        QuotaPerUnit: settings.QuotaPerUnit,
        USDExchangeRate: settings.USDExchangeRate,
        DisplayInCurrencyEnabled: settings.DisplayInCurrencyEnabled,
        DisplayTokenStatEnabled: settings.DisplayTokenStatEnabled,
        general_setting: {
          quota_display_type: parseCurrencyDisplayType(
            settings['general_setting.quota_display_type']
          ),
          custom_currency_symbol:
            settings['general_setting.custom_currency_symbol'] ?? '¤',
          custom_currency_exchange_rate:
            settings['general_setting.custom_currency_exchange_rate'] ?? 1,
        },
      }}
    />
  ),

  payment: (settings) => extensionPaymentSettingsSection().render(settings),

  'new-user-benefit': (_settings) => {
    const Section = extensionPaymentSettingsSection().newUserBenefitSection
    return Section ? <Section /> : null
  },

  checkin: (settings) => (
    <CheckinSettingsSection
      defaultValues={{
        enabled: settings['checkin_setting.enabled'],
        minQuota: settings['checkin_setting.min_quota'],
        maxQuota: settings['checkin_setting.max_quota'],
      }}
    />
  ),
}

export function getBillingSectionContent(
  sectionId: BillingSectionId,
  settings: BillingSettings
) {
  return BILLING_CONTENT[sectionId](settings)
}
