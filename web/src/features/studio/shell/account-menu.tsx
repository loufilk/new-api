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
import { useNavigate } from '@tanstack/react-router'
import { Check } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { useTheme } from '@/context/theme-provider'
import { useUserDisplay } from '@/hooks/use-user-display'
import {
  INTERFACE_LANGUAGE_OPTIONS,
  normalizeInterfaceLanguage,
} from '@/i18n/languages'
import { api } from '@/lib/api'
import { getUserAvatarFallback, getUserAvatarStyle } from '@/lib/avatar'
import { formatQuota } from '@/lib/format'
import { ROLE } from '@/lib/roles'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import { STUDIO_MAIN_SITE } from '../constants'
import { useStudioPreferencesStore } from '../stores/preferences-store'

const THEMES = [
  { value: 'light', label: 'Light' },
  { value: 'dark', label: 'Dark' },
  { value: 'system', label: 'System' },
] as const

export function StudioAccountMenu() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const user = useAuthStore((state) => state.auth.user)
  const display = useUserDisplay(user)
  const theme = useTheme()
  const setSignedOut = useStudioPreferencesStore((state) => state.setSignedOut)
  const [confirmOpen, setConfirmOpen] = useState(false)
  const avatarName = user?.username || display.displayName
  const language = normalizeInterfaceLanguage(i18n.language)
  // Only administrator accounts see a role; everyone else sees the group.
  const isAdmin = (user?.role ?? 0) >= ROLE.ADMIN
  const group = user?.group ? String(user.group) : t('Default group')

  const changeLanguage = async (code: string) => {
    await i18n.changeLanguage(code)
    try {
      await api.put('/api/user/self', { language: code })
    } catch {
      // Best-effort persistence; the interface language already changed.
    }
  }

  return (
    <>
      <DropdownMenu modal={false}>
        <DropdownMenuTrigger
          render={
            <Button
              type='button'
              variant='ghost'
              className='size-8 rounded-full p-0'
              aria-label={t('Account menu')}
            />
          }
        >
          <Avatar className='size-7'>
            <AvatarFallback
              className='text-xs font-semibold text-white'
              style={getUserAvatarStyle(avatarName)}
            >
              {getUserAvatarFallback(avatarName)}
            </AvatarFallback>
          </Avatar>
        </DropdownMenuTrigger>
        <DropdownMenuContent align='end' sideOffset={8} className='w-56'>
          <div className='flex flex-col gap-0.5 px-1.5 py-1.5'>
            <p className='truncate text-sm font-medium'>
              {display.displayName}
            </p>
            <p className='text-muted-foreground truncate text-xs'>
              {isAdmin ? `${t('Administrator')} · ` : null}
              {group} · {formatQuota(user?.quota ?? 0)}
            </p>
          </div>
          <DropdownMenuSeparator />
          <DropdownMenuItem
            onClick={() => void navigate({ to: STUDIO_MAIN_SITE.profile })}
          >
            {t('Profile')}
          </DropdownMenuItem>
          <DropdownMenuItem
            onClick={() => void navigate({ to: STUDIO_MAIN_SITE.wallet })}
          >
            {t('Wallet and billing')}
          </DropdownMenuItem>
          <DropdownMenuItem
            onClick={() => void navigate({ to: STUDIO_MAIN_SITE.usage })}
          >
            {t('Usage records')}
          </DropdownMenuItem>
          <DropdownMenuItem
            onClick={() => void navigate({ to: STUDIO_MAIN_SITE.security })}
          >
            {t('Security & Access')}
          </DropdownMenuItem>
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>{t('Language')}</DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              {INTERFACE_LANGUAGE_OPTIONS.map((option) => (
                <DropdownMenuItem
                  key={option.code}
                  onClick={() => void changeLanguage(option.code)}
                >
                  {option.label}
                  <Check
                    aria-hidden='true'
                    className={cn(
                      'ms-auto',
                      language !== option.code && 'hidden'
                    )}
                  />
                </DropdownMenuItem>
              ))}
            </DropdownMenuSubContent>
          </DropdownMenuSub>
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>{t('System theme')}</DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              {THEMES.map((option) => (
                <DropdownMenuItem
                  key={option.value}
                  onClick={() => theme.setTheme(option.value)}
                >
                  {t(option.label)}
                  <Check
                    aria-hidden='true'
                    className={cn(
                      'ms-auto',
                      theme.theme !== option.value && 'hidden'
                    )}
                  />
                </DropdownMenuItem>
              ))}
            </DropdownMenuSubContent>
          </DropdownMenuSub>
          <DropdownMenuItem
            onClick={() => void navigate({ to: STUDIO_MAIN_SITE.home })}
          >
            {t('Back to Wanchuan main site')}
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem
            variant='destructive'
            onClick={() => setConfirmOpen(true)}
          >
            {t('Sign out of Studio')}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      <ConfirmDialog
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        title={t('Sign out of Studio')}
        desc={t(
          'This only signs you out of Wanchuan Studio. You stay signed in to the Wanchuan main site.'
        )}
        confirmText={t('Sign out of Studio')}
        handleConfirm={() => {
          setConfirmOpen(false)
          setSignedOut(true)
        }}
        className='sm:max-w-sm'
      />
    </>
  )
}
