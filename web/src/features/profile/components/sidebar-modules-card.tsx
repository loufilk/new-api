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
import { useQuery } from '@tanstack/react-query'
import { LayoutDashboard } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { IconBadge } from '@/components/ui/icon-badge'
import { Switch } from '@/components/ui/switch'
import { parseSidebarModulesAdmin } from '@/features/system-settings/maintenance/config'
import { useStatus } from '@/hooks/use-status'
import { api } from '@/lib/api'
import { getAuthSessionEpoch } from '@/lib/auth-session'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

type SidebarModuleConfig = {
  enabled: boolean
  [key: string]: boolean
}

type SidebarModulesConfig = Record<string, SidebarModuleConfig>

type SectionDef = {
  key: string
  title: string
  description: string
  modules: { key: string; title: string; description: string }[]
}

export function SidebarModulesCard() {
  const { t } = useTranslation()
  const { status } = useStatus()
  const [loading, setLoading] = useState(false)
  const { user: currentUser, setUser } = useAuthStore((s) => s.auth)
  const userId = currentUser?.id ?? null
  const ownerEpoch = getAuthSessionEpoch()
  const [draft, setDraft] = useState<{
    userId: number | null
    ownerEpoch: number
    config: SidebarModulesConfig | null
  }>({ userId, ownerEpoch, config: null })
  if (draft.userId !== userId || draft.ownerEpoch !== ownerEpoch) {
    setDraft({ userId, ownerEpoch, config: null })
    setLoading(false)
  }
  const configQuery = useQuery({
    queryKey: ['profile', 'sidebar-modules', userId, ownerEpoch],
    queryFn: async (): Promise<SidebarModulesConfig> => {
      const res = requireServerSuccess((await api.get('/api/user/self')).data)
      const raw = res.data?.sidebar_modules
      if (!raw) return {}
      return typeof raw === 'string' ? JSON.parse(raw) : raw
    },
    retry: false,
    enabled: userId !== null,
    gcTime: 0,
    refetchOnWindowFocus: false,
    meta: { errorToast: false },
  })
  const config = draft.config ?? configQuery.data ?? {}
  const canEdit = userId !== null && configQuery.data !== undefined && !loading

  const sectionDefs: SectionDef[] = [
    {
      key: 'chat',
      title: t('Chat Area'),
      description: t('Text Generation and chat functions'),
      modules: [
        {
          key: 'playground',
          title: t('Text Generation'),
          description: t('AI model testing environment'),
        },
        {
          key: 'image',
          title: t('Image Generation'),
          description: t('Create images from text prompts'),
        },
      ],
    },
    {
      key: 'console',
      title: t('Console Area'),
      description: t('Data management and log viewing'),
      modules: [
        {
          key: 'detail',
          title: t('Dashboard'),
          description: t('System data statistics'),
        },
        {
          key: 'token',
          title: t('Token Management'),
          description: t('API token management'),
        },
        {
          key: 'log',
          title: t('Usage Logs'),
          description: t('API usage records'),
        },
        {
          key: 'audit',
          title: t('Audit Logs'),
          description: t('Login, security and access records'),
        },
        {
          key: 'midjourney',
          title: t('Drawing Logs'),
          description: t('Drawing task records'),
        },
        {
          key: 'task',
          title: t('Task Logs'),
          description: t('System task records'),
        },
      ],
    },
    {
      key: 'personal',
      title: t('Personal Center Area'),
      description: t('User personal functions'),
      modules: [
        {
          key: 'topup',
          title: t('Wallet Management'),
          description: t('Balance and top-up management'),
        },
        {
          key: 'personal',
          title: t('Personal Settings'),
          description: t('Personal info settings'),
        },
        {
          key: 'security',
          title: t('Security & Access'),
          description: t('Manage your security settings and account access'),
        },
      ],
    },
  ]

  const adminConfig = parseSidebarModulesAdmin(
    status?.SidebarModulesAdmin as string | null | undefined
  )
  const visibleSectionDefs = status
    ? sectionDefs.flatMap((section) => {
        const adminSection = adminConfig[section.key]
        if (!adminSection?.enabled) return []

        const modules = section.modules.filter(
          (module) => adminSection[module.key] === true
        )
        return modules.length ? [{ ...section, modules }] : []
      })
    : []

  const toggleSection = (sectionKey: string, val: boolean) => {
    if (!canEdit) return
    setDraft((previous) => ({
      userId,
      ownerEpoch,
      config: {
        ...(previous.config ?? config),
        [sectionKey]: {
          ...(previous.config ?? config)[sectionKey],
          enabled: val,
        },
      },
    }))
  }

  const toggleModule = (
    sectionKey: string,
    moduleKey: string,
    val: boolean
  ) => {
    if (!canEdit) return
    setDraft((previous) => ({
      userId,
      ownerEpoch,
      config: {
        ...(previous.config ?? config),
        [sectionKey]: {
          ...(previous.config ?? config)[sectionKey],
          [moduleKey]: val,
        },
      },
    }))
  }

  const handleSave = async () => {
    const ownsResult = () =>
      getAuthSessionEpoch() === ownerEpoch &&
      useAuthStore.getState().auth.user?.id === userId
    if (!canEdit || !ownsResult()) return
    setLoading(true)
    try {
      const serialized = JSON.stringify(config)
      const res = await api.put('/api/user/self', {
        sidebar_modules: serialized,
      })
      if (!ownsResult()) return
      if (res.data.success) {
        // Sync to auth-store so useSidebarConfig re-runs and the sidebar
        // updates immediately without needing a page refresh.
        const latestUser = useAuthStore.getState().auth.user
        if (latestUser?.id === userId) {
          setUser({ ...latestUser, sidebar_modules: serialized })
        }
        toast.success(t('Saved successfully'))
      } else {
        handleServerError(res.data, t('Save failed'))
      }
    } catch (error) {
      if (ownsResult()) {
        handleServerError(error, t('Save failed, please retry'))
      }
    } finally {
      if (ownsResult()) setLoading(false)
    }
  }

  const handleReset = () => {
    if (!canEdit) return
    const defaults: SidebarModulesConfig = {}
    for (const sec of visibleSectionDefs) {
      defaults[sec.key] = { enabled: true }
      for (const mod of sec.modules) defaults[sec.key][mod.key] = true
    }
    // Keep the retired preference inert, even when resetting visible modules.
    const legacyChat = config.chat?.chat
    if (typeof legacyChat === 'boolean') {
      defaults.chat = {
        ...(defaults.chat ?? { enabled: true }),
        chat: legacyChat,
      }
    }
    setDraft({ userId, ownerEpoch, config: defaults })
    toast.success(t('Reset to default configuration'))
  }

  if (!status) return null

  return (
    <Card data-card-hover='false' className='gap-0 overflow-hidden py-0'>
      <CardHeader className='border-b p-3 !pb-3 sm:p-5 sm:!pb-5'>
        <div className='flex items-center gap-3'>
          <IconBadge tone='info' size='title'>
            <LayoutDashboard />
          </IconBadge>
          <div className='min-w-0'>
            <CardTitle className='text-lg tracking-tight sm:text-xl'>
              {t('Sidebar Personal Settings')}
            </CardTitle>
            <CardDescription className='text-xs sm:text-sm'>
              {t('Customize sidebar display content')}
            </CardDescription>
          </div>
        </div>
      </CardHeader>
      <CardContent className='space-y-4 p-3 sm:space-y-5 sm:p-5'>
        {visibleSectionDefs.map((section) => {
          const sectionEnabled = config[section.key]?.enabled !== false
          return (
            <div
              key={section.key}
              className='bg-background/60 rounded-xl border p-3'
            >
              <div className='flex items-start justify-between gap-3'>
                <div className='min-w-0'>
                  <p className='text-sm font-medium'>{section.title}</p>
                  <p className='text-muted-foreground text-xs'>
                    {section.description}
                  </p>
                </div>
                <Switch
                  aria-label={section.title}
                  checked={sectionEnabled}
                  onCheckedChange={(v) => toggleSection(section.key, v)}
                  disabled={!canEdit}
                />
              </div>
              <div className='mt-3 grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-1'>
                {section.modules.map((mod) => (
                  <div
                    key={mod.key}
                    className={`flex min-h-16 items-center justify-between rounded-lg border p-3 ${
                      sectionEnabled ? '' : 'opacity-50'
                    }`}
                  >
                    <div className='mr-2 min-w-0'>
                      <p className='truncate text-sm font-medium'>
                        {mod.title}
                      </p>
                      <p className='text-muted-foreground truncate text-xs'>
                        {mod.description}
                      </p>
                    </div>
                    <Switch
                      aria-label={mod.title}
                      checked={config[section.key]?.[mod.key] !== false}
                      onCheckedChange={(v) =>
                        toggleModule(section.key, mod.key, v)
                      }
                      disabled={!canEdit || !sectionEnabled}
                    />
                  </div>
                ))}
              </div>
            </div>
          )
        })}

        <div className='flex flex-col-reverse gap-2 border-t pt-4 sm:flex-row sm:justify-end'>
          {configQuery.isError && (
            <Button
              variant='outline'
              disabled={configQuery.isFetching}
              onClick={() => void configQuery.refetch()}
            >
              {t('Retry')}
            </Button>
          )}
          <Button variant='outline' onClick={handleReset} disabled={!canEdit}>
            {t('Reset to Default')}
          </Button>
          <Button onClick={handleSave} disabled={!canEdit}>
            {loading ? t('Saving...') : t('Save Changes')}
          </Button>
        </div>
      </CardContent>
    </Card>
  )
}
