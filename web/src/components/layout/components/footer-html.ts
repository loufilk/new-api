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
import DOMPurify from 'dompurify'

function isExternalWebLink(href: string | null): boolean {
  if (!href) return false
  try {
    const destination = new URL(href, document.baseURI)
    return (
      (destination.protocol === 'https:' || destination.protocol === 'http:') &&
      destination.origin !== window.location.origin
    )
  } catch {
    return false
  }
}

export function sanitizeFooterHtml(content: string): string {
  if (!content || typeof window === 'undefined') return ''

  // Keep the footer's default sanitization. Collect just anchor targets for
  // the decision below, not the rich/media policy used by isolated pages.
  const fragment = DOMPurify.sanitize(content, {
    ADD_ATTR: (name, tag) => name === 'target' && tag === 'a',
    RETURN_DOM_FRAGMENT: true,
  })
  if (!fragment) return ''
  fragment.querySelectorAll('[target]').forEach((link) => {
    if (
      link.localName !== 'a' ||
      link.namespaceURI !== 'http://www.w3.org/1999/xhtml' ||
      link.getAttribute('target')?.trim().toLowerCase() !== '_blank' ||
      !isExternalWebLink(link.getAttribute('href'))
    ) {
      link.removeAttribute('target')
      return
    }

    const rel = new Set(
      (link.getAttribute('rel') ?? '')
        .toLowerCase()
        .split(/\s+/)
        .filter((token) => token && token !== 'opener')
    )
    rel.add('noopener')
    rel.add('noreferrer')
    link.setAttribute('target', '_blank')
    link.setAttribute('rel', [...rel].join(' '))
  })

  const template = document.createElement('template')
  template.content.append(fragment)
  return template.innerHTML
}
