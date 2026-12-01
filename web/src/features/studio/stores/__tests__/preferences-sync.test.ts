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
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { installFakeStudioGateway } from '../../storage/__tests__/fake-gateway'
import {
  initStudioStorage,
  resetStudioMemoryStorage,
  resetStudioStorage,
} from '../../storage/studio-db'
import { useStudioPreferencesStore } from '../preferences-store'

vi.mock('@/lib/api', () => ({
  api: { get: vi.fn(), put: vi.fn(), delete: vi.fn() },
}))
vi.mock('sonner', () => ({ toast: { info: vi.fn(), error: vi.fn() } }))

const RECORD = 'records/preferences/studio'
let gateway: ReturnType<typeof installFakeStudioGateway>

function preferences() {
  return useStudioPreferencesStore.getState()
}

beforeEach(() => {
  localStorage.clear()
  resetStudioStorage()
  resetStudioMemoryStorage()
  gateway = installFakeStudioGateway()
})

describe('studio preferences across devices', () => {
  test('with browser storage the preferences are final right after loading', () => {
    preferences().load(42)

    expect(preferences().synced).toBe(true)
  })

  test('while the storage decision is pending the preferences are not final', async () => {
    const decision = initStudioStorage()
    preferences().load(42)
    expect(preferences().synced).toBe(false)

    await decision
    await preferences().sync()
    expect(preferences().synced).toBe(true)
  })

  test('the server copy wins over the cache of this browser', async () => {
    await initStudioStorage()
    gateway.records.set(RECORD, {
      id: 'studio',
      favoriteModels: ['sora-2'],
      favoriteTemplates: ['t9'],
      welcomeSeen: true,
      dismissedAnnouncements: ['n1'],
    })
    preferences().load(42)
    preferences().toggleFavoriteModel('gpt-image-1')

    await preferences().sync()

    expect(preferences()).toMatchObject({
      favoriteModels: ['sora-2'],
      favoriteTemplates: ['t9'],
      welcomeSeen: true,
      dismissedAnnouncements: ['n1'],
      synced: true,
    })
    // The merged values are also what the next first paint starts from.
    preferences().load(42)
    expect(preferences().favoriteModels).toEqual(['sora-2'])
  })

  test('leaving the studio stays a choice of this browser and is never uploaded', async () => {
    await initStudioStorage()
    gateway.records.set(RECORD, { id: 'studio', signedOut: false })
    preferences().load(42)
    preferences().setSignedOut(true)

    await preferences().sync()
    preferences().toggleFavoriteModel('sora-2')

    expect(preferences().signedOut).toBe(true)
    await vi.waitFor(() =>
      expect(gateway.records.get(RECORD)).toMatchObject({
        favoriteModels: ['sora-2'],
      })
    )
    expect(gateway.records.get(RECORD)).not.toHaveProperty('signedOut')
  })

  test('the first sync of an account uploads what this browser already knew', async () => {
    localStorage.setItem(
      'studio-preferences:v1:user:42',
      JSON.stringify({ favoriteModels: ['sora-2'], welcomeSeen: true })
    )
    await initStudioStorage()
    preferences().load(42)

    await preferences().sync()

    await vi.waitFor(() =>
      expect(gateway.records.get(RECORD)).toMatchObject({
        id: 'studio',
        favoriteModels: ['sora-2'],
        welcomeSeen: true,
      })
    )
  })

  test('a welcome dialog seen in this browser stays seen when the server copy is older', async () => {
    localStorage.setItem(
      'studio-preferences:v1:user:42',
      JSON.stringify({ welcomeSeen: true })
    )
    await initStudioStorage()
    gateway.records.set(RECORD, { id: 'studio', welcomeSeen: false })
    preferences().load(42)

    await preferences().sync()

    expect(preferences().welcomeSeen).toBe(true)
    await vi.waitFor(() =>
      expect(gateway.records.get(RECORD)).toMatchObject({ welcomeSeen: true })
    )
  })

  test('an unreadable server copy leaves the preferences unconfirmed and uploads nothing', async () => {
    await initStudioStorage()
    preferences().load(42)
    gateway.offline = true

    await expect(preferences().sync()).rejects.toThrow()
    gateway.offline = false
    preferences().toggleFavoriteModel('sora-2')

    expect(preferences().synced).toBe(false)
    expect(preferences().favoriteModels).toEqual(['sora-2'])
    expect(gateway.records.has(RECORD)).toBe(false)
  })
})
