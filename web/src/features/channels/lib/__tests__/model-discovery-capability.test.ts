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
import { describe, expect, test } from 'vitest'

import { getChannelConfigurationState } from '../channel-configuration'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  transformFormDataToCreatePayload,
} from '../channel-form'
import { isBuiltinChannelModelFetchable } from '../model-discovery-capability'

describe('VolcEngine model discovery capability', () => {
  test.each([
    '',
    'https://ark.cn-beijing.volces.com',
    'https://ark.ap-southeast.bytepluses.com',
    'https://proxy.example/ark',
  ])('allows ordinary VolcEngine configuration %s', (base_url) => {
    expect(isBuiltinChannelModelFetchable({ type: 45, base_url })).toBe(true)
  })

  test.each([
    'doubao-coding-plan',
    ' doubao-coding-plan ',
    'https://ark.cn-beijing.volces.com/api/coding/v3',
    'https://proxy.example/api/%63oding/v3/',
    'unrecognized-plan',
  ])('does not offer discovery for unsupported plan address %s', (base_url) => {
    expect(isBuiltinChannelModelFetchable({ type: 45, base_url })).toBe(false)
  })

  test('keeps existing other-provider and unknown-provider capabilities', () => {
    expect(isBuiltinChannelModelFetchable({ type: 1 })).toBe(true)
    expect(
      isBuiltinChannelModelFetchable({ type: 26, base_url: 'glm-coding-plan' })
    ).toBe(true)
    expect(isBuiltinChannelModelFetchable({ type: 999 })).toBe(false)
  })

  test('a Coding Plan save preserves its inference alias and historical discovery settings without offering discovery', () => {
    const values = {
      ...CHANNEL_FORM_DEFAULT_VALUES,
      type: 45,
      name: 'existing-plan',
      key: '',
      base_url: 'doubao-coding-plan',
      upstream_model_update_check_enabled: true,
      upstream_model_update_auto_sync_enabled: true,
      settings:
        '{"upstream_model_update_check_enabled":true,"upstream_model_update_auto_sync_enabled":true,"retained_property":"unchanged"}',
    }
    const payload = transformFormDataToCreatePayload(values)
    expect(payload.channel.base_url).toBe('doubao-coding-plan')
    expect(JSON.parse(payload.channel.settings ?? '{}')).toMatchObject({
      upstream_model_update_check_enabled: true,
      upstream_model_update_auto_sync_enabled: true,
      retained_property: 'unchanged',
    })
    expect(
      getChannelConfigurationState(values, {}, true).blocks
        .upstreamModelDetection
    ).toBe('idle')
    expect(values.upstream_model_update_check_enabled).toBe(true)
  })

  test('a normal VolcEngine save retains the explicitly selected discovery configuration', () => {
    const values = {
      ...CHANNEL_FORM_DEFAULT_VALUES,
      type: 45,
      base_url: 'https://ark.cn-beijing.volces.com',
      upstream_model_update_check_enabled: true,
      upstream_model_update_auto_sync_enabled: true,
    }
    expect(
      JSON.parse(
        transformFormDataToCreatePayload(values).channel.settings ?? '{}'
      )
    ).toMatchObject({
      upstream_model_update_check_enabled: true,
      upstream_model_update_auto_sync_enabled: true,
    })
    expect(
      getChannelConfigurationState(values, {}, true).blocks
        .upstreamModelDetection
    ).toBe('configured')
  })
})
