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
import i18n, { type BackendModule } from 'i18next'
import LanguageDetector from 'i18next-browser-languagedetector'
import { initReactI18next } from 'react-i18next'

import {
  loadExtensionI18nOverride,
  type ExtensionLocaleKey,
} from '@/extensions'

import { adminQuotaTranslations } from './admin-quota-translations'
import { adminTaskTranslations } from './admin-task-translations'
import { consoleApiTranslations } from './console-api-translations'
import { keyDiagnosticTranslations } from './key-diagnostic-translations'
import {
  INTERFACE_LANGUAGE_OPTIONS,
  normalizeInterfaceLanguage,
  toIntlLocale,
  type InterfaceLanguageCode,
} from './languages'

type Bundle = { translation: Record<string, string> }
type LocaleModule = { default: Bundle } | Bundle

const coreLocaleLoaders: Record<
  InterfaceLanguageCode,
  () => Promise<LocaleModule>
> = {
  en: () => import('./locales/en.json'),
  zhCN: () => import('./locales/zh.json'),
  fr: () => import('./locales/fr.json'),
  ru: () => import('./locales/ru.json'),
  ja: () => import('./locales/ja.json'),
  vi: () => import('./locales/vi.json'),
  zhTW: () => import('./locales/zh-TW.json'),
}

// Public upstream feature strings remain separate from ChuanAPI overrides.
const integrationLocaleLoaders: typeof coreLocaleLoaders = {
  en: () => import('./upstream-order-plugins/en.json'),
  zhCN: () => import('./upstream-order-plugins/zh.json'),
  fr: () => import('./upstream-order-plugins/fr.json'),
  ru: () => import('./upstream-order-plugins/ru.json'),
  ja: () => import('./upstream-order-plugins/ja.json'),
  vi: () => import('./upstream-order-plugins/vi.json'),
  zhTW: () => import('./upstream-order-plugins/zh-TW.json'),
}

function normalizeBundle(module: LocaleModule): Bundle {
  if (module && typeof module === 'object' && 'default' in module) {
    return module.default
  }
  return module
}

async function loadLocalizedBundle(
  locale: InterfaceLanguageCode
): Promise<Bundle> {
  const [coreModule, integrationModule, extension] = await Promise.all([
    coreLocaleLoaders[locale](),
    integrationLocaleLoaders[locale](),
    loadExtensionI18nOverride(locale as ExtensionLocaleKey),
  ])
  const core = normalizeBundle(coreModule)
  return {
    translation: {
      ...core.translation,
      ...normalizeBundle(integrationModule).translation,
      ...keyDiagnosticTranslations[locale],
      ...adminQuotaTranslations[locale],
      ...adminTaskTranslations[locale],
      ...consoleApiTranslations[locale],
      ...extension?.translation,
    },
  }
}

const localeBackend: BackendModule = {
  type: 'backend',
  init() {},
  read(language, _namespace, callback) {
    void (async () => {
      try {
        const bundle = await loadLocalizedBundle(
          normalizeInterfaceLanguage(language)
        )
        callback(null, bundle.translation)
      } catch (error) {
        callback(
          error instanceof Error ? error : new Error('Failed to load locale'),
          false
        )
      }
    })()
  },
}

// Search engines state no language of their own: most report English whatever
// the site is written in. They get the language the server wrote the page in.
const SEARCH_ENGINE =
  /(?:google|bing|yandex|duckduck|apple)bot|spider|crawler|Google-InspectionTool/i

function initialLanguage(): InterfaceLanguageCode | undefined {
  try {
    const saved = window.localStorage.getItem('i18nextLng')
    // The detector filters whitespace before calling convertDetectedLanguage.
    // Normalize legacy saved aliases through the application's allowlisted codes.
    if (saved?.trim()) return normalizeInterfaceLanguage(saved)
  } catch {
    // Storage can be blocked by browser privacy settings; use the navigator.
  }
  if (SEARCH_ENGINE.test(navigator.userAgent)) {
    return normalizeInterfaceLanguage(document.documentElement.lang)
  }
  return undefined
}

function writeDocumentLanguage(language: string) {
  document.documentElement.lang = toIntlLocale(language) ?? 'en'
}

let initPromise: Promise<typeof i18n> | null = null

/** Initialize i18next before React mounts while loading only active locales. */
export function initI18n(): Promise<typeof i18n> {
  if (initPromise) return initPromise
  const language = initialLanguage()
  i18n.on('languageChanged', writeDocumentLanguage)
  initPromise = i18n
    .use(localeBackend)
    .use(LanguageDetector)
    .use(initReactI18next)
    .init({
      lng: language,
      fallbackLng: 'en',
      supportedLngs: INTERFACE_LANGUAGE_OPTIONS.map(
        (language) => language.code
      ),
      load: 'currentOnly',
      nsSeparator: false,
      debug: import.meta.env.DEV,
      interpolation: {
        escapeValue: false,
      },
      detection: {
        order: ['navigator'],
        caches: ['localStorage'],
        convertDetectedLanguage: normalizeInterfaceLanguage,
      },
    })
    .then(() => i18n)
  return initPromise
}

export default i18n
