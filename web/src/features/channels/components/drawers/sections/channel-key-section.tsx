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
import { useTranslation } from 'react-i18next'

import { ADD_MODE_OPTIONS } from '../../../constants'
import { useChannelEditorContext } from '../channel-editor-context'
import { PluginCredentialPanel } from '../plugin-credential-panel'
import { ChannelCodexCredential } from './channel-codex-credential'
import { ChannelSelectField } from './channel-form-fields'
import { ChannelKeyField } from './channel-key-field'

/** The key, or the plugin login that replaces it, and how keys are used. */
export function ChannelKeySection() {
  const { t } = useTranslation()
  const {
    isEditing,
    isMultiKeyChannel,
    sensitiveLocked,
    canEditSensitive,
    values,
    plugin,
    supportsMultipleKeys,
    loginChannelId,
    setLoginRequest,
  } = useChannelEditorContext()
  const loginPlugin = plugin.hasLogin ? plugin.bound : undefined
  const addModes = ADD_MODE_OPTIONS.filter((option) => {
    if (option.value === 'single') return true
    // Batch mode makes one channel per key line, and a login plugin has none.
    return supportsMultipleKeys && !(loginPlugin && option.value === 'batch')
  })

  return (
    <>
      {!isEditing && (
        <ChannelSelectField
          name='multi_key_mode'
          label={t('Add Mode')}
          disabled={sensitiveLocked}
          options={addModes.map((option) => ({
            value: option.value,
            label: t(option.label),
          }))}
        />
      )}

      {loginPlugin ? (
        <PluginCredentialPanel
          channelId={loginChannelId}
          multiKey={isMultiKeyChannel}
          disabled={!canEditSensitive}
          onLogin={(keyIndex, add) => {
            if (loginChannelId === null) return
            setLoginRequest({
              channelId: loginChannelId,
              keyIndex,
              add,
              plugin: loginPlugin,
            })
          }}
        />
      ) : (
        <ChannelKeyField />
      )}

      {values.type === 57 && <ChannelCodexCredential />}

      {isMultiKeyChannel && !loginPlugin && (
        <ChannelSelectField
          name='key_mode'
          label={t('Key Update Mode')}
          description={
            values.key_mode === 'replace'
              ? t('Replace mode: Will completely replace all existing keys')
              : t(
                  'Append mode: New keys will be added to the end of the existing key list'
                )
          }
          disabled={sensitiveLocked}
          options={[
            { value: 'append', label: t('Append to existing keys') },
            { value: 'replace', label: t('Replace all existing keys') },
          ]}
        />
      )}

      {(isMultiKeyChannel ||
        (!isEditing && values.multi_key_mode === 'multi_to_single')) && (
        <ChannelSelectField
          name='multi_key_type'
          label={t('Multi-Key Strategy')}
          description={
            values.multi_key_type === 'polling' ? (
              <span className='text-warning'>
                {t(
                  'Polling mode requires Redis and memory cache, otherwise performance will be significantly degraded'
                )}
              </span>
            ) : (
              t('Randomly select a key from the pool for each request')
            )
          }
          disabled={sensitiveLocked}
          options={[
            { value: 'random', label: t('Random') },
            { value: 'polling', label: t('Polling') },
          ]}
        />
      )}
    </>
  )
}
