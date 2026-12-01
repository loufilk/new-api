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
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, resolve } from 'node:path'

import { describe, expect, test } from 'vitest'

import chuanapiConsoleZh from '@/extensions/chuanapi/i18n/console-locales/zh.json'
import chuanapiZh from '@/extensions/chuanapi/i18n/locales/zh.json'
import en from '@/extensions/chuanapi/i18n/studio-locales/en.json'
import fr from '@/extensions/chuanapi/i18n/studio-locales/fr.json'
import ja from '@/extensions/chuanapi/i18n/studio-locales/ja.json'
import ru from '@/extensions/chuanapi/i18n/studio-locales/ru.json'
import vi from '@/extensions/chuanapi/i18n/studio-locales/vi.json'
import zhTW from '@/extensions/chuanapi/i18n/studio-locales/zh-TW.json'
import zh from '@/extensions/chuanapi/i18n/studio-locales/zh.json'
import coreZh from '@/i18n/locales/zh.json'

type Bundle = { translation: Record<string, string> }

const studioRoot = resolve(import.meta.dirname, '..')
const translated: [string, Bundle][] = [
  ['zh', zh],
  ['zh-TW', zhTW],
  ['fr', fr],
  ['ru', ru],
  ['ja', ja],
  ['vi', vi],
]

function sourceFiles(directory: string): string[] {
  return readdirSync(directory).flatMap((name) => {
    const path = join(directory, name)
    if (statSync(path).isDirectory()) {
      return name === '__tests__' ? [] : sourceFiles(path)
    }
    return /\.tsx?$/.test(name) ? [path] : []
  })
}

function placeholders(text: string): string[] {
  return [...(text.match(/\{\{\w+\}\}/g) ?? [])].sort()
}

describe('studio translations', () => {
  test('every literal passed to t() in the studio has a Chinese translation', () => {
    const known = new Set([
      ...Object.keys((coreZh as Bundle).translation),
      ...Object.keys((chuanapiZh as Bundle).translation),
      ...Object.keys((chuanapiConsoleZh as Bundle).translation),
      ...Object.keys((zh as Bundle).translation),
    ])
    const missing = new Set<string>()
    for (const file of sourceFiles(studioRoot)) {
      const source = readFileSync(file, 'utf8')
      for (const match of source.matchAll(
        /(?<![\w.])t\(\s*'((?:[^'\\\n]|\\.)*)'/g
      )) {
        const key = match[1].replaceAll("\\'", "'")
        if (!known.has(key)) missing.add(key)
      }
    }
    expect([...missing]).toEqual([])
  })

  test.each(translated)(
    '%s covers the same keys as Simplified Chinese',
    (_name, bundle) => {
      expect(Object.keys(bundle.translation).sort()).toEqual(
        Object.keys((zh as Bundle).translation).sort()
      )
    }
  )

  test.each(translated)('%s keeps every placeholder', (_name, bundle) => {
    const broken = Object.entries(bundle.translation).filter(
      ([key, value]) =>
        !value.trim() || placeholders(key).join() !== placeholders(value).join()
    )
    expect(broken).toEqual([])
  })

  test('the sign-out confirmation uses the wording fixed by the product spec', () => {
    expect(
      (zh as Bundle).translation[
        'This only signs you out of Wanchuan Studio. You stay signed in to the Wanchuan main site.'
      ]
    ).toBe('仅退出万川视图站，万川主站仍保持登录。')
  })

  test('English only overrides keys that exist in the translated bundles', () => {
    const keys = new Set(Object.keys((zh as Bundle).translation))
    expect(
      Object.keys((en as Bundle).translation).filter((key) => !keys.has(key))
    ).toEqual([])
  })
})
