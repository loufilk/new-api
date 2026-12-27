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
import { Link } from '@tanstack/react-router'
import {
  ArrowRight,
  BookOpen,
  Check,
  ChevronDown,
  ChevronUp,
  Copy,
  CreditCard,
  FileText,
  KeyRound,
  RadioTower,
  TerminalSquare,
  type LucideIcon,
} from 'lucide-react'
import { useId, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { SectionPageLayout } from '@/components/layout'
import {
  CardStaggerContainer,
  CardStaggerItem,
} from '@/components/page-transition'
import { Button } from '@/components/ui/button'
import { fetchTokenKey, getApiKeys } from '@/features/keys/api'
import type { ApiKey } from '@/features/keys/types'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'
import { getUserModels } from '@/lib/api'
import { API_BASE_URL } from '@/lib/api-url'
import { handleServerError } from '@/lib/handle-server-error'
import { ROLE } from '@/lib/roles'
import { requireServerSuccess } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import {
  useApiInfo,
  useDashboardContentVisibility,
  useFAQ,
} from '../../hooks/use-status-data'
import { AdminOperationsPanel } from './admin-operations-panel'
import { AnnouncementsPanel } from './announcements-panel'
import { ApiInfoPanel } from './api-info-panel'
import { CustomerGlance } from './customer-glance'
import { FAQPanel } from './faq-panel'
import { PerformanceHealthPanel } from './performance-health-panel'
import { UptimePanel } from './uptime-panel'

const SETUP_GUIDE_VISIBILITY_STORAGE_KEY =
  'dashboard_overview_setup_guide_expanded'

type InternalDashboardActionPath =
  | '/keys'
  | '/wallet'
  | '/channels'
  | '/usage-logs'
type ExternalDashboardActionPath = '/playground' | '/pricing'

type DashboardActionTarget =
  | { to: InternalDashboardActionPath; external?: false }
  | { to: ExternalDashboardActionPath; external: true }

type StartStep = DashboardActionTarget & {
  title: string
  description: string
  icon: LucideIcon
  completed: boolean
}

type QuickAction = DashboardActionTarget & {
  title: string
  description: string
  icon: LucideIcon
  adminOnly?: boolean
}

interface RequestExample {
  endpoint: string
  model: string
  keyName: string
  keyId?: number
  displayKey: string
  ready: boolean
}

function getSavedSetupGuideExpanded(): boolean | null {
  if (typeof window === 'undefined') return null
  const saved = window.localStorage.getItem(SETUP_GUIDE_VISIBILITY_STORAGE_KEY)
  if (saved === 'expanded') return true
  if (saved === 'collapsed') return false
  return null
}

function saveSetupGuideExpanded(expanded: boolean): void {
  if (typeof window === 'undefined') return
  window.localStorage.setItem(
    SETUP_GUIDE_VISIBILITY_STORAGE_KEY,
    expanded ? 'expanded' : 'collapsed'
  )
}

function getCurrentOrigin(): string {
  if (typeof window === 'undefined') return ''
  return window.location.origin
}

function normalizeEndpoint(sourceUrl?: string): string {
  const fallback = `${API_BASE_URL || getCurrentOrigin()}/v1/chat/completions`
  const trimmed = sourceUrl?.trim()
  if (!trimmed) return fallback

  const withoutTrailingSlash = trimmed.replace(/\/+$/, '')
  if (withoutTrailingSlash.endsWith('/v1/chat/completions')) {
    return withoutTrailingSlash
  }
  if (withoutTrailingSlash.endsWith('/v1')) {
    return `${withoutTrailingSlash}/chat/completions`
  }
  return `${withoutTrailingSlash}/v1/chat/completions`
}

function getPreferredKey(keys: ApiKey[]): ApiKey | null {
  return keys.find((item) => item.status === 1) ?? keys[0] ?? null
}

function formatDisplayKey(key?: string): string {
  if (!key) return 'sk-...'
  if (key.length <= 14) return key
  return `${key.slice(0, 7)}...${key.slice(-4)}`
}

function buildCurlCommand(args: {
  endpoint: string
  apiKey: string
  model: string
}): string {
  return [
    `curl ${args.endpoint} \\`,
    '  -H "Content-Type: application/json" \\',
    `  -H "Authorization: Bearer ${args.apiKey}" \\`,
    `  -d '{"model":"${args.model}","messages":[{"role":"user","content":"Say hello in one sentence."}]}'`,
  ].join('\n')
}

function StartStepItem(props: { step: StartStep; index: number }) {
  const className =
    'hover:bg-muted/60 focus-visible:ring-ring/50 flex min-w-0 items-center gap-3.5 rounded-2xl px-3 py-3 text-start transition-colors outline-none focus-visible:ring-2'
  const content = (
    <>
      <span
        aria-hidden
        className={cn(
          'flex size-8 shrink-0 items-center justify-center rounded-full text-sm font-semibold tabular-nums',
          props.step.completed
            ? 'bg-success/12 text-success'
            : 'bg-primary text-primary-foreground'
        )}
      >
        {props.step.completed ? <Check className='size-4' /> : props.index + 1}
      </span>
      <span className='min-w-0 flex-1'>
        <span
          className={cn(
            'block text-sm font-semibold',
            props.step.completed && 'text-muted-foreground'
          )}
        >
          {props.step.title}
        </span>
        <span className='text-muted-foreground block text-sm'>
          {props.step.description}
        </span>
      </span>
      <ArrowRight
        className='text-muted-foreground size-4 shrink-0'
        aria-hidden='true'
      />
    </>
  )
  return (
    <li>
      {props.step.external ? (
        <a href={props.step.to} className={className}>
          {content}
        </a>
      ) : (
        <Link to={props.step.to} className={className}>
          {content}
        </Link>
      )}
    </li>
  )
}

function RequestPreview(props: { example: RequestExample }) {
  const { t } = useTranslation()
  const [isCopying, setIsCopying] = useState(false)
  const { copyToClipboard } = useCopyToClipboard({ notify: false })
  const previewCurl = buildCurlCommand({
    endpoint: props.example.endpoint,
    apiKey: props.example.displayKey,
    model: props.example.model,
  })
  const previewLines = previewCurl.split('\n')
  const handleCopyRequest = async () => {
    if (!props.example.keyId || isCopying) return

    setIsCopying(true)
    try {
      const result = await fetchTokenKey(props.example.keyId)
      const key = result.success && result.data?.key ? result.data.key : ''
      if (!key) {
        handleServerError(result, t('Failed to copy to clipboard'))
        return
      }

      const realCurl = buildCurlCommand({
        endpoint: props.example.endpoint,
        apiKey: `sk-${key}`,
        model: props.example.model,
      })
      const copied = await copyToClipboard(realCurl)
      if (copied) {
        toast.success(t('Copied to clipboard'))
      } else {
        toast.error(t('Failed to copy to clipboard'))
      }
    } catch (error) {
      handleServerError(error, t('Failed to copy to clipboard'))
    } finally {
      setIsCopying(false)
    }
  }

  return (
    <div className='bg-muted/60 flex min-w-0 flex-col rounded-2xl p-4'>
      <div className='flex items-center justify-between gap-3'>
        <div className='min-w-0'>
          <p className='text-sm font-semibold'>{t('First API request')}</p>
          <p className='text-muted-foreground truncate text-sm'>
            {props.example.ready
              ? props.example.keyName
              : t('Create an API key to unlock the real request')}
          </p>
        </div>
        {props.example.ready ? (
          <Button
            variant='outline'
            size='sm'
            className='rounded-full px-3'
            disabled={isCopying}
            onClick={handleCopyRequest}
            aria-label={t('Copy ready-to-run curl')}
          >
            <Copy data-icon='inline-start' />
            {isCopying ? t('Loading') : t('Copy')}
          </Button>
        ) : (
          <Button
            size='sm'
            variant='outline'
            className='rounded-full px-3'
            render={<Link to='/keys' />}
          >
            {t('Create API Key')}
          </Button>
        )}
      </div>
      <pre className='mt-4 flex-1 overflow-x-auto font-mono text-xs leading-6'>
        {previewLines.map((line) => (
          <code key={line} className='text-muted-foreground block' title={line}>
            {line}
          </code>
        ))}
      </pre>
    </div>
  )
}

function CompactQuickAction(props: { action: QuickAction }) {
  const Icon = props.action.icon

  return (
    <Button
      variant='secondary'
      size='sm'
      className='h-8 rounded-full px-3.5'
      render={
        props.action.external ? (
          <a href={props.action.to} />
        ) : (
          <Link to={props.action.to} />
        )
      }
    >
      <Icon data-icon='inline-start' />
      <span>{props.action.title}</span>
    </Button>
  )
}

export function OverviewDashboard() {
  const { t } = useTranslation()
  const setupGuideId = useId()
  const setupGuideToggleRef = useRef<HTMLButtonElement>(null)
  const user = useAuthStore((state) => state.auth.user)
  const { items: apiInfoItems } = useApiInfo()
  const { items: faqItems } = useFAQ()
  const {
    apiInfo: showApiInfoPanel,
    announcements: showAnnouncementsPanel,
    faq: faqEnabled,
    uptimeKuma: showUptimePanel,
  } = useDashboardContentVisibility()
  const [manualSetupGuideExpanded, setManualSetupGuideExpanded] = useState<
    boolean | null
  >(() => getSavedSetupGuideExpanded())

  const requestCount = Number(user?.request_count ?? 0)
  const remainQuota = Number(user?.quota ?? 0)
  const usedQuota = Number(user?.used_quota ?? 0)
  const isAdmin = Boolean(user?.role && user.role >= ROLE.ADMIN)
  // An empty panel tells a customer nothing; an administrator needs the hint.
  const showFAQPanel = faqEnabled && (isAdmin || faqItems.length > 0)

  const apiKeysQuery = useQuery({
    queryKey: ['dashboard', 'overview', 'api-keys'],
    queryFn: async () => {
      const result = requireServerSuccess(await getApiKeys({ p: 1, size: 10 }))
      return result.success ? (result.data?.items ?? []) : []
    },
    staleTime: 60 * 1000,
  })

  const modelsQuery = useQuery({
    queryKey: ['dashboard', 'overview', 'user-models'],
    queryFn: async () => {
      const result = requireServerSuccess(await getUserModels())
      return result.success ? (result.data ?? []) : []
    },
    staleTime: 5 * 60 * 1000,
  })

  const preferredKey = useMemo(
    () => getPreferredKey(apiKeysQuery.data ?? []),
    [apiKeysQuery.data]
  )

  const startSteps = useMemo<StartStep[]>(
    () => [
      {
        title: t('Create API Key'),
        description: t('Create a key for your app or service'),
        to: '/keys',
        icon: KeyRound,
        completed: Boolean(preferredKey),
      },
      {
        title: t('Add credits'),
        description: t('Keep enough balance before production traffic'),
        to: '/wallet',
        icon: CreditCard,
        completed: remainQuota > 0 || usedQuota > 0,
      },
      {
        title: t('Send a request'),
        description: t('Verify routing with Text Generation or your client'),
        to: '/playground',
        external: true,
        icon: TerminalSquare,
        completed: requestCount > 0,
      },
    ],
    [preferredKey, remainQuota, requestCount, t, usedQuota]
  )

  const quickActions = useMemo<QuickAction[]>(
    () => [
      {
        title: t('API Keys'),
        description: t('Create a key for your app or service'),
        to: '/keys',
        icon: KeyRound,
      },
      {
        title: t('Channels'),
        description: t('Configure upstream providers and routing.'),
        to: '/channels',
        icon: RadioTower,
        adminOnly: true,
      },
      {
        title: t('Usage Logs'),
        description: t('Inspect requests, errors, and billing details'),
        to: '/usage-logs',
        icon: FileText,
      },
      {
        title: t('Pricing'),
        description: t('Review model rates before scaling traffic'),
        to: '/pricing',
        external: true,
        icon: BookOpen,
      },
    ],
    [t]
  )

  const visibleQuickActions = useMemo(
    () => quickActions.filter((action) => !action.adminOnly || isAdmin),
    [isAdmin, quickActions]
  )

  const requestExample = useMemo<RequestExample>(() => {
    const endpoint = normalizeEndpoint(apiInfoItems[0]?.url)
    const model = modelsQuery.data?.[0] ?? 'gpt-4o-mini'
    const keyName = preferredKey?.name ?? t('No API key yet')
    const ready = Boolean(preferredKey?.id && model)

    return {
      endpoint,
      model,
      keyName,
      keyId: preferredKey?.id,
      displayKey: preferredKey
        ? formatDisplayKey(`sk-${preferredKey.key}`)
        : 'sk-...',
      ready,
    }
  }, [apiInfoItems, modelsQuery.data, preferredKey, t])

  const completedStepCount = startSteps.filter((step) => step.completed).length
  const setupComplete = completedStepCount === startSteps.length
  const setupStatusReady = apiKeysQuery.isFetched && Boolean(user)
  const setupGuideExpanded =
    // Administrators open this page to run the site, not to make a first call.
    manualSetupGuideExpanded ?? (setupStatusReady && !setupComplete && !isAdmin)
  const showContentPanels =
    isAdmin ||
    showApiInfoPanel ||
    showAnnouncementsPanel ||
    showFAQPanel ||
    showUptimePanel

  const handleSetupGuideToggle = () => {
    const nextExpanded = !setupGuideExpanded
    setManualSetupGuideExpanded(nextExpanded)
    saveSetupGuideExpanded(nextExpanded)
    if (!nextExpanded && (setupComplete || isAdmin)) {
      setupGuideToggleRef.current?.focus()
    }
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Overview')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        {setupStatusReady && (setupComplete || isAdmin) && (
          <Button
            ref={setupGuideToggleRef}
            variant='ghost'
            size='sm'
            className='text-muted-foreground hover:text-foreground h-auto min-h-7 max-w-[60vw] whitespace-normal'
            aria-expanded={setupGuideExpanded}
            aria-controls={setupGuideId}
            onClick={handleSetupGuideToggle}
          >
            {t('Setup guide')}
          </Button>
        )}
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='mx-auto flex w-full max-w-7xl flex-col gap-4'>
          {isAdmin && <AdminOperationsPanel />}
          <div id={setupGuideId} hidden={!setupGuideExpanded}>
            {setupGuideExpanded && (
              <section className='bg-card shadow-surface rounded-3xl p-5 sm:p-7'>
                <div className='flex flex-wrap items-start justify-between gap-3'>
                  <div className='max-w-xl space-y-1.5'>
                    <h3 className='text-xl leading-tight font-semibold tracking-[-0.02em] sm:text-2xl'>
                      {t('Build on your API gateway in minutes')}
                    </h3>
                    <p className='text-muted-foreground text-sm leading-6'>
                      {t(
                        'Create a key, add credit, then paste the example into your terminal.'
                      )}
                    </p>
                  </div>
                  <Button
                    variant='ghost'
                    size='sm'
                    className='text-muted-foreground rounded-full'
                    aria-expanded={setupGuideExpanded}
                    aria-controls={setupGuideId}
                    onClick={handleSetupGuideToggle}
                  >
                    <ChevronUp data-icon='inline-start' />
                    {t('Hide setup guide')}
                  </Button>
                </div>
                <div className='mt-5 grid items-stretch gap-5 lg:grid-cols-2'>
                  <ol className='-mx-3 space-y-0.5'>
                    {startSteps.map((step, index) => (
                      <StartStepItem
                        key={step.title}
                        step={step}
                        index={index}
                      />
                    ))}
                  </ol>
                  <RequestPreview example={requestExample} />
                </div>
                <div className='mt-5 flex flex-wrap gap-2'>
                  {visibleQuickActions.map((action) => (
                    <CompactQuickAction key={action.title} action={action} />
                  ))}
                </div>
              </section>
            )}
          </div>
          {!setupGuideExpanded && !setupComplete && !isAdmin && (
            <section className='bg-card shadow-surface flex flex-wrap items-center justify-between gap-4 rounded-3xl px-5 py-4'>
              <div className='min-w-0'>
                <div className='flex flex-wrap items-center gap-x-2.5'>
                  <h3 className='text-sm font-semibold'>{t('Setup guide')}</h3>
                  <span className='text-muted-foreground text-sm'>
                    {t('Setup progress: {{completed}}/{{total}}', {
                      completed: completedStepCount,
                      total: startSteps.length,
                    })}
                  </span>
                </div>
                <p className='text-muted-foreground text-sm'>
                  {t('Setup guide is collapsed. Expand it anytime.')}
                </p>
              </div>
              <div className='flex flex-wrap items-center gap-2'>
                {visibleQuickActions.map((action) => (
                  <CompactQuickAction key={action.title} action={action} />
                ))}
                <Button
                  size='sm'
                  className='h-8 rounded-full px-3.5'
                  aria-expanded={setupGuideExpanded}
                  aria-controls={setupGuideId}
                  onClick={handleSetupGuideToggle}
                >
                  <ChevronDown data-icon='inline-start' />
                  {t('Show setup guide')}
                </Button>
              </div>
            </section>
          )}

          {!isAdmin && <CustomerGlance />}

          {showContentPanels && (
            <CardStaggerContainer className='grid grid-cols-1 items-start gap-4 lg:grid-cols-2'>
              {isAdmin && (
                <CardStaggerItem className='lg:col-span-2'>
                  <PerformanceHealthPanel />
                </CardStaggerItem>
              )}
              {showApiInfoPanel && (
                <CardStaggerItem>
                  <ApiInfoPanel />
                </CardStaggerItem>
              )}
              {showAnnouncementsPanel && (
                <CardStaggerItem>
                  <AnnouncementsPanel />
                </CardStaggerItem>
              )}
              {showFAQPanel && (
                <CardStaggerItem>
                  <FAQPanel />
                </CardStaggerItem>
              )}
              {showUptimePanel && (
                <CardStaggerItem>
                  <UptimePanel hideWhenEmpty={!isAdmin} />
                </CardStaggerItem>
              )}
            </CardStaggerContainer>
          )}
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
