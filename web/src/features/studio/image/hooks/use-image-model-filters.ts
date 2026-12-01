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

import type { ModelFilter } from '../../components/model-picker'
import { imageMaxReferences, imageResolutionsFor } from '../../lib/capabilities'
import type { StudioModel } from '../../lib/catalog'

/** Capability filters for the model picker; a filter no model passes is left out. */
export function useImageModelFilters(models: StudioModel[]): ModelFilter[] {
  const { t } = useTranslation()
  const filters: ModelFilter[] = [
    {
      id: 'references',
      label: t('Reference images'),
      test: (model) => imageMaxReferences(model) > 0,
    },
    {
      id: '2k',
      label: '2K',
      test: (model) => imageResolutionsFor(model).includes('2k'),
    },
    {
      id: '4k',
      label: '4K',
      test: (model) => imageResolutionsFor(model).includes('4k'),
    },
  ]
  return filters.filter((filter) =>
    models.some((model) => filter.test(model.name))
  )
}
