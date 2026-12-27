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

import { FIELD_DESCRIPTIONS } from '../../../constants'
import { ChannelNumberField } from './channel-form-fields'

export function ChannelPriorityFields() {
  const { t } = useTranslation()

  return (
    <div className='grid gap-4 sm:grid-cols-2'>
      <ChannelNumberField
        name='priority'
        label={t('Priority')}
        description={t(FIELD_DESCRIPTIONS.PRIORITY)}
      />
      <ChannelNumberField
        name='weight'
        label={t('Weight')}
        description={t(FIELD_DESCRIPTIONS.WEIGHT)}
      />
    </div>
  )
}
