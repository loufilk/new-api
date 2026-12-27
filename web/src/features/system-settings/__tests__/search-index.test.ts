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
import { readdirSync, readFileSync } from 'node:fs'
import path from 'node:path'

import { describe, expect, it } from 'vitest'

import { findSettingsPage } from '../pages'
import { SETTINGS_SEARCH_INDEX } from '../search-index'

const SOURCE = path.resolve('src')
const FORM_FOLDERS = ['features/system-settings', 'extensions/chuanapi']
const LABELS = [
  /<FormLabel[^>]*>\s*\{t\(\s*(['"])(.*?)\1/gs,
  /<SettingsSwitchField[^>]*?\blabel=\{t\(\s*(['"])(.*?)\1/gs,
]

/** Labels of forms that report to the save bar but are not in the list. */
const NOT_LISTED: Record<string, string[]> = {
  // Only while the secret is being replaced.
  'features/system-settings/auth/canvas-integration/index.tsx': [
    'Keep the previous secret active',
  ],
  // Retired; no page shows it.
  'features/system-settings/content/model-test-section.tsx': [
    'Enable automatic model tests',
    'Enable model intelligence monitoring',
  ],
  // One switch for each list, named after the list by its page.
  'features/system-settings/content/option-list-toolbar.tsx': ['Enable'],
  // On the model pricing page, which search opens as a whole.
  'features/system-settings/models/model-ratio-form.tsx': ['Expose ratio API'],
  // Built from the name of the network.
  'extensions/chuanapi/payment/usdt-settings-section.tsx': [
    '{{network}} bonus (%)',
  ],
}

type SettingsForm = { file: string; labels: string[] }

function settingsForms(): SettingsForm[] {
  return FORM_FOLDERS.flatMap((folder) =>
    (readdirSync(path.join(SOURCE, folder), { recursive: true }) as string[])
      .filter((file) => file.endsWith('.tsx') && !file.includes('__tests__'))
      .map((file) => {
        const code = readFileSync(path.join(SOURCE, folder, file), 'utf8')
        return {
          file: path.posix.join(folder, file.split(path.sep).join('/')),
          labels: /SettingsSave(?:Form|Entry)/.test(code)
            ? LABELS.flatMap((label) =>
                [...code.matchAll(label)].map((match) => match[2])
              )
            : [],
        }
      })
      .filter((form) => form.labels.length > 0)
  )
}

describe('the list of settings the search window offers', () => {
  const listed = new Set(
    SETTINGS_SEARCH_INDEX.flatMap((group) => group.settings)
  )
  const forms = settingsForms()

  it('has every setting of every form', () => {
    expect(forms.length).toBeGreaterThan(30)
    const missing = forms.flatMap(({ file, labels }) =>
      labels
        .filter((name) => !listed.has(name))
        .filter((name) => !NOT_LISTED[file]?.includes(name))
        .map((name) => `${file}: ${name}`)
    )
    expect(missing).toEqual([])
  })

  it('has no exception that is no longer needed', () => {
    const labels = new Map(forms.map((form) => [form.file, form.labels]))
    for (const [file, names] of Object.entries(NOT_LISTED)) {
      expect(labels.get(file), file).toEqual(expect.arrayContaining(names))
    }
  })

  it('only leads to pages and settings that exist', () => {
    for (const group of SETTINGS_SEARCH_INDEX) {
      expect(findSettingsPage(group.address), group.address).toBeDefined()
      if (!group.shownBy) continue
      const shown = SETTINGS_SEARCH_INDEX.find(
        (other) =>
          other.address === group.address &&
          // The switch may also hide the panel these settings are in.
          (!other.inside || other.inside === group.inside) &&
          !other.shownBy &&
          other.settings.includes(group.shownBy ?? '')
      )
      expect(shown, `${group.address}: ${group.shownBy}`).toBeDefined()
    }
  })

  it('names each setting once per place', () => {
    const places = SETTINGS_SEARCH_INDEX.flatMap((group) =>
      group.settings.map(
        (name) => `${group.address} ${group.inside ?? ''} ${name}`
      )
    )
    expect(places.filter((place, at) => places.indexOf(place) !== at)).toEqual(
      []
    )
  })
})
