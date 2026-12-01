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
import { Outlet } from '@tanstack/react-router'
import { useEffect } from 'react'

import { SkipToMain } from '@/components/skip-to-main'
import { useAuthStore } from '@/stores/auth-store'

import { refreshStudioBalance } from '../lib/balance'
import { resumeStudioTasks } from '../lib/task-runner'
import { syncStudioTasks, TASK_SYNC_INTERVAL_MS } from '../lib/task-sync'
import {
  initStudioStorage,
  refreshStudioStorageUsage,
  reportStudioLoadFailure,
  reportStudioSaveFailure,
  type StudioCollection,
  useStudioStorageStore,
} from '../storage/studio-db'
import { uploadLocalStudioData } from '../storage/upload-local-data'
import { useStudioAssetStore } from '../stores/asset-store'
import { useStudioCanvasStore } from '../stores/canvas-store'
import { useStudioDraftStore } from '../stores/draft-store'
import { useStudioNotificationStore } from '../stores/notification-store'
import { useStudioPreferencesStore } from '../stores/preferences-store'
import { useStudioTaskStore } from '../stores/task-store'
import { StudioSignedOut } from './signed-out'
import { StudioHeader } from './studio-header'
import { StudioNav } from './studio-nav'
import { StudioTour } from './tour'

/**
 * Load one collection into its store. With cloud storage, data this browser
 * still holds from before is copied up first, so the store reads it back.
 */
async function openStudioCollection(
  userId: number,
  collection: StudioCollection,
  remote: boolean,
  hydrate: (ownerId: number) => Promise<void>
): Promise<void> {
  if (remote) {
    await uploadLocalStudioData(userId, collection).catch(
      reportStudioSaveFailure
    )
    // The account may have changed while the copy was running.
    if (useAuthStore.getState().auth.user?.id !== userId) return
  }
  await hydrate(userId)
}

/** Shell of the studio: top bar, left navigation and the routed page. */
export function StudioLayout() {
  const userId = useAuthStore((state) => state.auth.user?.id ?? null)
  const preferencesOwner = useStudioPreferencesStore((state) => state.ownerId)
  const signedOut = useStudioPreferencesStore((state) => state.signedOut)

  useEffect(() => {
    if (userId === null) return
    // Drafts hold another account's files when the user switched accounts.
    if (useStudioAssetStore.getState().ownerId !== userId) {
      useStudioDraftStore.getState().reset()
    }
    let current = true
    // Asked before `load`, so the preferences know a decision is pending.
    const storage = initStudioStorage()
    useStudioPreferencesStore.getState().load(userId)
    // Nothing hydrates before it is known where the data lives.
    void storage.then((mode) => {
      if (!current) return
      const remote = mode === 'remote'
      void refreshStudioStorageUsage()
      useStudioPreferencesStore.getState().sync().catch(reportStudioLoadFailure)
      openStudioCollection(
        userId,
        'assets',
        remote,
        useStudioAssetStore.getState().hydrate
      ).catch(reportStudioLoadFailure)
      openStudioCollection(
        userId,
        'canvases',
        remote,
        useStudioCanvasStore.getState().hydrate
      ).catch(reportStudioLoadFailure)
      openStudioCollection(
        userId,
        'notifications',
        remote,
        useStudioNotificationStore.getState().hydrate
      ).catch(reportStudioLoadFailure)
      openStudioCollection(
        userId,
        'tasks',
        remote,
        useStudioTaskStore.getState().hydrate
      )
        .then(resumeStudioTasks)
        .catch(reportStudioLoadFailure)
    })
    void refreshStudioBalance()
    return () => {
      current = false
    }
  }, [userId])

  // With account storage, other devices may be working on the same account.
  const remote = useStudioStorageStore((state) => state.mode === 'remote')
  useEffect(() => {
    if (!remote || userId === null) return
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') void syncStudioTasks()
    }, TASK_SYNC_INTERVAL_MS)
    return () => window.clearInterval(timer)
  }, [remote, userId])

  // Coming back from the main-site wallet: show the topped-up balance.
  useEffect(() => {
    const onVisible = () => {
      if (document.visibilityState === 'visible') {
        void refreshStudioBalance(true)
      }
    }
    document.addEventListener('visibilitychange', onVisible)
    window.addEventListener('focus', onVisible)
    return () => {
      document.removeEventListener('visibilitychange', onVisible)
      window.removeEventListener('focus', onVisible)
    }
  }, [])

  // Unmount pages on sign-out so their queries do not refetch without a session.
  if (userId === null || preferencesOwner !== userId) return null
  if (signedOut) return <StudioSignedOut />

  return (
    <div className='bg-background flex h-svh flex-col'>
      <SkipToMain />
      <StudioHeader />
      <div className='flex min-h-0 flex-1'>
        <StudioNav variant='rail' />
        <main id='content' className='min-w-0 flex-1 overflow-y-auto'>
          <Outlet />
        </main>
      </div>
      <StudioNav variant='bar' />
      <StudioTour />
    </div>
  )
}
