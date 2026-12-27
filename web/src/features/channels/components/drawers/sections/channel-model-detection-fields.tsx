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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { getUpstreamUpdateMeta } from '../../../lib/channel-editor'
import { useChannelEditorContext } from '../channel-editor-context'
import { ChannelSwitchField, ChannelTextField } from './channel-form-fields'

const VISIBLE_DETECTED_MODELS = 8

/** Regular checks for models the upstream added or removed. */
export function ChannelModelDetectionFields() {
  const { t } = useTranslation()
  const { values, sensitiveLocked } = useChannelEditorContext()
  const { lastCheckTime, detectedModels } = useMemo(
    () => getUpstreamUpdateMeta(values.settings),
    [values.settings]
  )
  const hiddenCount = detectedModels.length - VISIBLE_DETECTED_MODELS

  return (
    <>
      <ChannelSwitchField
        name='upstream_model_update_check_enabled'
        label={t('Upstream Model Update Check')}
        description={t('Periodically check for upstream model changes')}
        disabled={sensitiveLocked}
      />
      <ChannelSwitchField
        name='upstream_model_update_auto_sync_enabled'
        label={t('Auto Sync Upstream Models')}
        description={t(
          'Automatically sync model list when upstream changes are detected'
        )}
        disabled={
          sensitiveLocked || !values.upstream_model_update_check_enabled
        }
      />
      <ChannelTextField
        name='upstream_model_update_ignored_models'
        label={t('Ignored upstream models')}
        placeholder={t('e.g., gpt-4.1-nano,regex:^claude-.*$,regex:^sora-.*$')}
        description={t(
          'Comma-separated exact model names. Prefix with regex: to ignore by regular expression.'
        )}
      />
      <dl className='text-muted-foreground space-y-2 border-t pt-3 text-xs'>
        <div>
          <dt className='text-foreground inline font-medium'>
            {t('Last check time')}:
          </dt>{' '}
          <dd className='inline'>{lastCheckTime}</dd>
        </div>
        <div>
          <dt className='text-foreground inline font-medium'>
            {t('Last detected addable models')}:
          </dt>{' '}
          <dd className='inline break-all'>
            {detectedModels.length === 0
              ? t('None')
              : detectedModels.slice(0, VISIBLE_DETECTED_MODELS).join(', ')}
            {hiddenCount > 0 && (
              <span className='ms-1'>
                {t('({{total}} total, {{omit}} omitted)', {
                  total: detectedModels.length,
                  omit: hiddenCount,
                })}
              </span>
            )}
          </dd>
        </div>
      </dl>
    </>
  )
}
