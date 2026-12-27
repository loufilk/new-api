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
import { SettingsSaveProvider } from '../components/settings-save'
import { RatioSettingsCard } from '../models/ratio-settings-card'

const defaultPricingSettings = {
  ModelPrice: '',
  ModelRatio: '',
  CacheRatio: '',
  CreateCacheRatio: '',
  CompletionRatio: '',
  ImageRatio: '',
  AudioRatio: '',
  AudioCompletionRatio: '',
  ExposeRatioEnabled: false,
  'billing_setting.billing_mode': '{}',
  'billing_setting.billing_expr': '{}',
  'billing_setting.plugin_billing_expr': '{}',
  'tool_price_setting.prices': '{}',
}

/** What each model costs. Shown as a tab of the model management page. */
export function ModelPricingPanel() {
  return (
    <SettingsSaveProvider>
      <SettingsArea defaultSettings={defaultPricingSettings}>
        {(settings) => {
          const {
            'billing_setting.billing_mode': BillingMode,
            'billing_setting.billing_expr': BillingExpr,
            'billing_setting.plugin_billing_expr': PluginBillingExpr,
            'tool_price_setting.prices': toolPrices,
            ...prices
          } = settings
          return (
            <RatioSettingsCard
              titleKey='Model Pricing'
              modelDefaults={{
                ...prices,
                BillingMode,
                BillingExpr,
                PluginBillingExpr,
              }}
              toolPricesDefault={toolPrices}
              visibleTabs={[
                'models',
                'unset-models',
                'tool-prices',
                'upstream-sync',
              ]}
            />
          )
        }}
      </SettingsArea>
    </SettingsSaveProvider>
  )
}
