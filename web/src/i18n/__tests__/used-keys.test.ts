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

import { expect, test } from 'vitest'

import { loadChuanapiI18nOverride } from '@/extensions/chuanapi/i18n'

import { adminQuotaTranslations } from '../admin-quota-translations'
import { adminTaskTranslations } from '../admin-task-translations'
import { consoleApiTranslations } from '../console-api-translations'
import { keyDiagnosticTranslations } from '../key-diagnostic-translations'
import { INTERFACE_LANGUAGE_OPTIONS } from '../languages'
import { STATIC_I18N_KEYS } from '../static-keys'

const SOURCE = path.resolve('src')
const FILES = {
  en: 'en',
  zhCN: 'zh',
  zhTW: 'zh-TW',
  fr: 'fr',
  ja: 'ja',
  ru: 'ru',
  vi: 'vi',
} as const

const CALL =
  /(?<![\w.])(?:i18next\.|i18n\.)?t\(\s*(['"])((?:\\.|(?!\1)[^\\])*)\1/g

function literal(text: string): string {
  return text
    .replaceAll(/\\u([\da-f]{4})/gi, (_, code: string) =>
      String.fromCharCode(Number.parseInt(code, 16))
    )
    .replaceAll(String.raw`\n`, '\n')
    .replaceAll(/\\(.)/g, '$1')
}

function usedKeys(): Map<string, string> {
  const keys = new Map<string, string>()
  for (const key of STATIC_I18N_KEYS) keys.set(key, 'i18n/static-keys.ts')
  for (const file of readdirSync(SOURCE, { recursive: true }) as string[]) {
    if (!/\.tsx?$/.test(file) || /__tests__|\.test\./.test(file)) continue
    const code = readFileSync(path.join(SOURCE, file), 'utf8')
    for (const match of code.matchAll(CALL)) {
      const key = literal(match[2])
      if (/\p{L}/u.test(key)) keys.set(key, file)
    }
  }
  return keys
}

function readBundle(folder: string, file: string): Record<string, string> {
  const text = readFileSync(path.join(SOURCE, 'i18n', folder, file), 'utf8')
  return JSON.parse(text).translation
}

const used = usedKeys()

// The key itself is the English text, so English cannot miss one.
const translated = INTERFACE_LANGUAGE_OPTIONS.map(
  (language) => language.code
).filter((code) => code !== 'en')

test.each(translated)(
  'every text the interface shows has a %s entry',
  async (locale) => {
    const file = `${FILES[locale]}.json`
    const extension = await loadChuanapiI18nOverride(locale)
    const texts: Record<string, string> = {
      ...readBundle('locales', file),
      ...readBundle('upstream-order-plugins', file),
      ...keyDiagnosticTranslations[locale],
      ...adminQuotaTranslations[locale],
      ...adminTaskTranslations[locale],
      ...consoleApiTranslations[locale],
      ...extension?.translation,
    }
    const missing = [...used]
      .filter(([key]) => !(key in texts) && !(`${key}_other` in texts))
      .map(([key, source]) => `${source}: ${key}`)
    expect(missing).toEqual([])
  }
)

test('all console API messages preserve the English placeholders in every locale', () => {
  const source = consoleApiTranslations.en
  for (const bundle of Object.values(consoleApiTranslations)) {
    expect(Object.keys(bundle).sort()).toEqual(Object.keys(source).sort())
    for (const [key, value] of Object.entries(bundle)) {
      expect(value.trim()).not.toBe('')
      expect(value.match(/{{\w+}}/g)?.sort()).toEqual(
        key.match(/{{\w+}}/g)?.sort()
      )
    }
  }
})
