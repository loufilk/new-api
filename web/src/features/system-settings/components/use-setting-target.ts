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
import { useLocation } from '@tanstack/react-router'
import { useEffect, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'

/** One setting on a settings page, by the translation keys of its names. */
export type SettingTarget = {
  name: string
  /** The tab or collapsed panel that shows the setting. */
  inside?: string
  /** The setting to point at while its value keeps this one from showing. */
  shownBy?: string
}

declare module '@tanstack/history' {
  interface HistoryState {
    /** The setting the search window was asked to show. */
    setting?: SettingTarget
  }
}

/** The page may still be loading, but must not jump long after it appeared. */
const GIVE_UP_AFTER_MS = 5000
const HIGHLIGHT_MS = 2400

/** Some names are followed by a unit or by the mode they apply to. */
function findByText(root: Element, selector: string, text: string) {
  return [...root.querySelectorAll<HTMLElement>(selector)].find(
    (element) =>
      !element.closest('[hidden]') &&
      (element.textContent?.trim() === text ||
        element.firstChild?.textContent?.trim() === text)
  )
}

/**
 * Opens the tab or panel with this name and returns what it shows. Other tabs
 * have settings of the same name, so only its own content may be searched.
 */
function openContainer(root: Element, name: string): Element | null {
  const tab = findByText(root, '[role="tab"]', name)
  const trigger = tab ?? findByText(root, 'button[aria-expanded]', name)
  if (!trigger) return null
  if (
    trigger.getAttribute(tab ? 'aria-selected' : 'aria-expanded') !== 'true'
  ) {
    trigger.click()
  }
  const content = trigger.getAttribute('aria-controls')
  return content ? document.querySelector(`[id="${content}"]`) : null
}

function pointAt(element: HTMLElement) {
  const row =
    element.closest<HTMLElement>(
      '[data-slot="form-item"], [data-slot="settings-switch-row"]'
    ) ?? element
  row.scrollIntoView({ block: 'center' })
  row.dataset.settingFound = ''
  window.setTimeout(() => delete row.dataset.settingFound, HIGHLIGHT_MS)
  if (element instanceof HTMLLabelElement) {
    element.control?.focus({ preventScroll: true })
  }
}

/**
 * Scrolls to the setting chosen in the search window and highlights it, as soon
 * as this block shows it.
 */
export function useSettingTarget(
  container: RefObject<HTMLElement | null>,
  active: boolean
) {
  const { t } = useTranslation()
  const target = useLocation({ select: (location) => location.state.setting })
  // Choosing the same setting again is a new visit.
  const visit = useLocation({
    select: (location) => location.state.__TSR_key,
  })

  useEffect(() => {
    const root = container.current
    if (!active || !target || !root) return
    const { inside, name, shownBy } = target

    const reveal = () => {
      const content = inside ? openContainer(root, t(inside)) : root
      // A switch can hide the panel itself, not only the settings in it.
      if (!content && !shownBy) return false
      const element =
        (content
          ? (findByText(content, 'label', t(name)) ??
            findByText(content, 'h2, h3, h4, legend', t(name)))
          : undefined) ??
        (shownBy ? findByText(content ?? root, 'label', t(shownBy)) : undefined)
      if (element) pointAt(element)
      return element !== undefined
    }
    if (reveal()) return

    const observer = new MutationObserver(() => {
      if (reveal()) stop()
    })
    const timer = window.setTimeout(() => stop(), GIVE_UP_AFTER_MS)
    const stop = () => {
      observer.disconnect()
      window.clearTimeout(timer)
    }
    observer.observe(root, {
      attributeFilter: ['aria-controls', 'aria-expanded', 'hidden'],
      childList: true,
      subtree: true,
    })
    return stop
    // The language only matters while looking for the setting.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active, container, target, visit])
}
