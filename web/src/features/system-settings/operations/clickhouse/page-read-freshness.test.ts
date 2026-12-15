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
import { afterEach, describe, expect, it, vi } from 'vitest'

import {
  beginPageReadFreshness,
  FAILED_PAGE_READ,
  SUCCESSFUL_PAGE_READ,
  pageReadResponseFreshness,
} from './page-read-freshness'

afterEach(() => {
  vi.useRealTimers()
})

describe('ClickHouse passive page-read freshness', () => {
  it('subtracts transport and expires the two observations without a refresh', () => {
    vi.useFakeTimers({
      toFake: ['setTimeout', 'clearTimeout', 'performance', 'Date'],
    })
    const started = beginPageReadFreshness()
    vi.advanceTimersByTime(750)
    const read = pageReadResponseFreshness(started, 1000, 60_000)
    const notify = vi.fn()
    const stop = read.subscribe(notify)
    try {
      expect(read.getSnapshot()).toBe(SUCCESSFUL_PAGE_READ | FAILED_PAGE_READ)
      vi.setSystemTime(new Date('2020-01-01T00:00:00Z'))
      vi.advanceTimersByTime(249)
      expect(read.getSnapshot()).toBe(SUCCESSFUL_PAGE_READ | FAILED_PAGE_READ)
      expect(notify).not.toHaveBeenCalled()
      vi.advanceTimersByTime(1)
      expect(read.getSnapshot()).toBe(FAILED_PAGE_READ)
      expect(notify).toHaveBeenCalledTimes(1)
      vi.advanceTimersByTime(59_000)
      expect(read.getSnapshot()).toBe(0)
      expect(notify).toHaveBeenCalledTimes(2)
    } finally {
      stop()
    }
  })

  it('suppresses expired evidence on delivery and does not trust missing limits', () => {
    vi.useFakeTimers({ toFake: ['performance'] })
    const started = beginPageReadFreshness()
    vi.advanceTimersByTime(1001)
    expect(pageReadResponseFreshness(started, 1000, 60_000).getSnapshot()).toBe(
      FAILED_PAGE_READ
    )
    expect(
      pageReadResponseFreshness(started, null, 300_001).getSnapshot()
    ).toBe(0)
  })

  it('keeps the first request valid across an ordinary pageshow and focus', () => {
    const started = beginPageReadFreshness()
    window.dispatchEvent(
      new PageTransitionEvent('pageshow', { persisted: false })
    )
    window.dispatchEvent(new FocusEvent('blur'))
    window.dispatchEvent(new FocusEvent('focus'))
    document.body.dispatchEvent(new FocusEvent('focus', { bubbles: true }))
    expect(pageReadResponseFreshness(started, 60_000, null).getSnapshot()).toBe(
      SUCCESSFUL_PAGE_READ
    )
  })

  it('does not present evidence fetched during a hidden window', () => {
    const visibility = vi.spyOn(document, 'visibilityState', 'get')
    visibility.mockReturnValue('hidden')
    const hidden = beginPageReadFreshness()
    expect(pageReadResponseFreshness(hidden, 60_000, null).getSnapshot()).toBe(
      0
    )
    visibility.mockReturnValue('visible')
    document.dispatchEvent(new Event('visibilitychange'))
    expect(pageReadResponseFreshness(hidden, 60_000, null).getSnapshot()).toBe(
      0
    )
  })

  it('invalidates pending and displayed results across freeze or BFCache', () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'performance'] })
    const started = beginPageReadFreshness()
    const read = pageReadResponseFreshness(started, 60_000, null)
    const notify = vi.fn()
    const stop = read.subscribe(notify)
    try {
      expect(read.getSnapshot()).toBe(SUCCESSFUL_PAGE_READ)
      expect(notify).not.toHaveBeenCalled()
      document.dispatchEvent(new Event('freeze'))
      document.dispatchEvent(new Event('resume'))
      expect(read.getSnapshot()).toBe(0)
      expect(notify).toHaveBeenCalled()
      expect(
        pageReadResponseFreshness(started, 60_000, null).getSnapshot()
      ).toBe(0)
      const next = beginPageReadFreshness()
      const renewed = pageReadResponseFreshness(next, 60_000, null)
      expect(renewed.getSnapshot()).toBe(SUCCESSFUL_PAGE_READ)
      window.dispatchEvent(
        new PageTransitionEvent('pageshow', { persisted: true })
      )
      expect(renewed.getSnapshot()).toBe(0)
      expect(pageReadResponseFreshness(next, 60_000, null).getSnapshot()).toBe(
        0
      )
    } finally {
      stop()
    }
  })
})
