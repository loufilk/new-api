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
import { toast } from 'sonner'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { installFakeStudioGateway } from '../../storage/__tests__/fake-gateway'
import { STUDIO_STORAGE_SAVE_FAILED } from '../../storage/errors'
import {
  initStudioStorage,
  resetStudioMemoryStorage,
  resetStudioStorage,
} from '../../storage/studio-db'
import { useStudioCanvasStore } from '../canvas-store'

vi.mock('@/lib/api', () => ({
  api: { get: vi.fn(), put: vi.fn(), delete: vi.fn() },
}))
vi.mock('sonner', () => ({ toast: { info: vi.fn(), error: vi.fn() } }))

let gateway: ReturnType<typeof installFakeStudioGateway>

/** Let the rejected background writes reach their handlers. */
async function settleWrites(): Promise<void> {
  await new Promise((resolve) => setTimeout(resolve, 0))
}

beforeEach(async () => {
  resetStudioStorage()
  resetStudioMemoryStorage()
  gateway = installFakeStudioGateway()
  useStudioCanvasStore.setState({
    ownerId: null,
    hydrated: false,
    canvases: [],
  })
})

describe('failed studio writes', () => {
  test('a burst of failed cloud writes shows one toast and keeps the state', async () => {
    await initStudioStorage()
    await useStudioCanvasStore.getState().hydrate(1)
    gateway.offline = true

    const first = useStudioCanvasStore.getState().createCanvas({ name: 'a' })
    useStudioCanvasStore.getState().createCanvas({ name: 'b' })
    useStudioCanvasStore.getState().renameCanvas(first.id, 'renamed')
    await settleWrites()

    expect(toast.error).toHaveBeenCalledTimes(1)
    expect(toast.error).toHaveBeenCalledWith(STUDIO_STORAGE_SAVE_FAILED)
    expect(
      useStudioCanvasStore
        .getState()
        .canvases.map((canvas) => canvas.name)
        .sort()
    ).toEqual(['b', 'renamed'])
  })

  test('a later failure is reported again once the first toast is old', async () => {
    await initStudioStorage()
    await useStudioCanvasStore.getState().hydrate(1)
    gateway.offline = true
    const clock = vi.spyOn(Date, 'now').mockReturnValue(1_000_000)

    useStudioCanvasStore.getState().createCanvas({ name: 'a' })
    await settleWrites()
    clock.mockReturnValue(1_000_000 + 60_000)
    useStudioCanvasStore.getState().createCanvas({ name: 'b' })
    await settleWrites()

    expect(toast.error).toHaveBeenCalledTimes(2)
  })

  test('browser-local storage never shows the cloud failure toast', async () => {
    gateway.enabled = false
    await initStudioStorage()
    await useStudioCanvasStore.getState().hydrate(1)

    useStudioCanvasStore.getState().createCanvas({ name: 'a' })
    await settleWrites()

    expect(toast.error).not.toHaveBeenCalled()
  })
})
