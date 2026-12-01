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
import { Link } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { useUserDisplay } from '@/hooks/use-user-display'
import { useAuthStore } from '@/stores/auth-store'

import { STUDIO_MAIN_SITE } from '../constants'
import { useStudioPreferencesStore } from '../stores/preferences-store'

/**
 * Shown after "退出登录" in the studio. The main-site session is untouched,
 * so coming back is one click and needs no credentials.
 */
export function StudioSignedOut() {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  const display = useUserDisplay(user)
  const setSignedOut = useStudioPreferencesStore((state) => state.setSignedOut)

  return (
    <main className='bg-background flex h-svh flex-col items-center justify-center gap-4 p-6 text-center'>
      <h1 className='text-2xl font-semibold'>
        {t('You have signed out of Wanchuan Studio')}
      </h1>
      <p className='text-muted-foreground max-w-md text-sm'>
        {t('You are still signed in to the Wanchuan main site.')}
      </p>
      <div className='flex flex-wrap justify-center gap-2'>
        <Button onClick={() => setSignedOut(false)}>
          {t('Continue as {{name}}', { name: display.displayName })}
        </Button>
        <Button variant='outline' render={<Link to={STUDIO_MAIN_SITE.home} />}>
          {t('Back to Wanchuan main site')}
        </Button>
      </div>
    </main>
  )
}
