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
import { render } from '@testing-library/react'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { installFakeStudioGateway } from '../../storage/__tests__/fake-gateway'
import { localStudioStorage } from '../../storage/local-backend'
import {
  resetStudioMemoryStorage,
  resetStudioStorage,
} from '../../storage/studio-db'
import { resetStudioUploadNotice } from '../../storage/upload-local-data'
import { useStudioAssetStore } from '../../stores/asset-store'
import { useStudioCanvasStore } from '../../stores/canvas-store'
import { useStudioNotificationStore } from '../../stores/notification-store'
import { useStudioPreferencesStore } from '../../stores/preferences-store'
import { useStudioTaskStore } from '../../stores/task-store'
import { StudioLayout } from '../studio-layout'

vi.mock('@/lib/api', () => ({
  api: { get: vi.fn(), put: vi.fn(), delete: vi.fn() },
}))
vi.mock('sonner', () => ({ toast: { info: vi.fn(), error: vi.fn() } }))
vi.mock('@/stores/auth-store', async () => {
  const { create } = await import('zustand')
  return { useAuthStore: create(() => ({ auth: { user: { id: 42 } } })) }
})
vi.mock('@tanstack/react-router', () => ({ Outlet: () => null }))
vi.mock('@/components/skip-to-main', () => ({ SkipToMain: () => null }))
vi.mock('../../lib/balance', () => ({ refreshStudioBalance: vi.fn() }))
vi.mock('../../lib/task-runner', () => ({ resumeStudioTasks: vi.fn() }))
vi.mock('../studio-header', () => ({ StudioHeader: () => null }))
vi.mock('../studio-nav', () => ({ StudioNav: () => null }))
vi.mock('../signed-out', () => ({ StudioSignedOut: () => null }))
vi.mock('../tour', () => ({ StudioTour: () => null }))

const STATUS = '/api/studio/storage/status'
let gateway: ReturnType<typeof installFakeStudioGateway>

function canvas(id: string) {
  return {
    id,
    name: id,
    document: { nodes: [], edges: [] },
    favorite: false,
    createdAt: 1,
    updatedAt: 1,
  }
}

function canvasNames(): string[] {
  return useStudioCanvasStore.getState().canvases.map((item) => item.name)
}

beforeEach(() => {
  localStorage.clear()
  resetStudioStorage()
  resetStudioMemoryStorage()
  resetStudioUploadNotice()
  gateway = installFakeStudioGateway()
  useStudioAssetStore.setState({ ownerId: null, hydrated: false, assets: [] })
  useStudioCanvasStore.setState({
    ownerId: null,
    hydrated: false,
    canvases: [],
  })
  useStudioTaskStore.setState({ ownerId: null, hydrated: false, tasks: [] })
  useStudioNotificationStore.setState({ ownerId: null, notifications: [] })
  useStudioPreferencesStore.setState({ ownerId: null, synced: false })
})

describe('entering the studio', () => {
  test('nothing is read until the gateway has said where the data lives', async () => {
    gateway.records.set('records/canvases/server', canvas('server'))
    await localStudioStorage.putRecord(42, 'tasks', 't1', { id: 't1' })
    const answer = vi.mocked(api.get).getMockImplementation()
    let release = () => {}
    const held = new Promise<void>((resolve) => {
      release = resolve
    })
    vi.mocked(api.get).mockImplementation(async (...args) => {
      if (args[0] === STATUS) await held
      return answer?.(...args)
    })

    render(<StudioLayout />)
    await vi.waitFor(() =>
      expect(api.get).toHaveBeenCalledWith(STATUS, expect.anything())
    )

    expect(api.get).toHaveBeenCalledTimes(1)
    expect(useStudioCanvasStore.getState().ownerId).toBeNull()
    expect(useStudioTaskStore.getState().ownerId).toBeNull()
    expect(useStudioPreferencesStore.getState().synced).toBe(false)

    release()
    await vi.waitFor(() => expect(canvasNames()).toEqual(['server']))
    await vi.waitFor(() =>
      expect(useStudioPreferencesStore.getState().synced).toBe(true)
    )
  })

  test('data this browser kept from before is copied to the account and shown', async () => {
    await localStudioStorage.putRecord(42, 'canvases', 'mine', canvas('mine'))

    render(<StudioLayout />)

    await vi.waitFor(() => expect(canvasNames()).toEqual(['mine']))
    expect(gateway.records.get('records/canvases/mine')).toEqual(canvas('mine'))
  })

  test('without cloud storage the browser data is used and nothing is uploaded', async () => {
    gateway.enabled = false
    await localStudioStorage.putRecord(42, 'canvases', 'mine', canvas('mine'))

    render(<StudioLayout />)

    await vi.waitFor(() => expect(canvasNames()).toEqual(['mine']))
    expect(api.get).toHaveBeenCalledTimes(1)
    expect(api.put).not.toHaveBeenCalled()
    expect(useStudioPreferencesStore.getState().synced).toBe(true)
  })

  test('an unreachable cloud storage is reported instead of showing an empty studio', async () => {
    const { toast } = await import('sonner')
    const answer = vi.mocked(api.get).getMockImplementation()
    vi.mocked(api.get).mockImplementation(async (...args) => {
      if (args[0] !== STATUS) throw new Error('Network Error')
      return answer?.(...args)
    })

    render(<StudioLayout />)

    await vi.waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith(
        'Could not load your cloud storage. Reload the page to try again.'
      )
    )
    expect(toast.error).toHaveBeenCalledTimes(1)
    expect(useStudioCanvasStore.getState().hydrated).toBe(false)
  })
})
