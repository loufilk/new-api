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
import { useNavigate, useRouterState } from '@tanstack/react-router'
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { useIsMobile } from '@/hooks/use-mobile'

import { useStudioPreferencesStore } from '../stores/preferences-store'
import { useStudioShellStore } from '../stores/shell-store'
import { isStudioTaskActive, useStudioTaskStore } from '../stores/task-store'
import { DESKTOP_TOUR, MOBILE_TOUR } from './tour-steps'

const CARD_WIDTH = 320
const GAP = 12

function isUserBusy(): boolean {
  const element = document.activeElement
  const typing =
    element instanceof HTMLInputElement ||
    element instanceof HTMLTextAreaElement ||
    (element instanceof HTMLElement && element.isContentEditable)
  return typing || useStudioTaskStore.getState().tasks.some(isStudioTaskActive)
}

function findTarget(target: string): HTMLElement | null {
  const matches = document.querySelectorAll<HTMLElement>(
    `[data-tour="${target}"]`
  )
  // The same marker exists in the rail and in the mobile bar; use the visible one.
  for (const element of matches) {
    if (element.getClientRects().length > 0) return element
  }
  return null
}

/** First-visit welcome dialog plus the step-by-step spotlight tour. */
export function StudioTour() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const mobile = useIsMobile()
  const steps = mobile ? MOBILE_TOUR : DESKTOP_TOUR
  const step = useStudioShellStore((state) => state.tourStep)
  const setStep = useStudioShellStore((state) => state.setTourStep)
  const ownerId = useStudioPreferencesStore((state) => state.ownerId)
  const welcomeSeen = useStudioPreferencesStore((state) => state.welcomeSeen)
  // With cloud storage, "seen" is only known once the account copy arrived.
  const synced = useStudioPreferencesStore((state) => state.synced)
  const markWelcomeSeen = useStudioPreferencesStore(
    (state) => state.markWelcomeSeen
  )
  const pathname = useRouterState({
    select: (state) => state.location.pathname,
  })
  // Offer the tour once per account, and never on top of work in progress.
  const [busyOnArrival] = useState(isUserBusy)
  const [welcomeClosed, setWelcomeClosed] = useState(false)
  const welcomeOpen =
    ownerId !== null &&
    synced &&
    !welcomeSeen &&
    !welcomeClosed &&
    !busyOnArrival
  const [rect, setRect] = useState<DOMRect | null>(null)
  const cardRef = useRef<HTMLDivElement>(null)

  const current = step === null ? null : (steps[step] ?? null)

  useEffect(() => {
    if (step !== null && !current) setStep(null)
  }, [step, current, setStep])

  useEffect(() => {
    if (current?.route && pathname.replace(/\/$/, '') !== current.route) {
      void navigate({ to: current.route })
    }
  }, [current, pathname, navigate])

  useLayoutEffect(() => {
    if (!current) return
    const measure = () => {
      const element = findTarget(current.target)
      element?.scrollIntoView?.({ block: 'nearest' })
      setRect(element?.getBoundingClientRect() ?? null)
    }
    measure()
    // The target may mount a moment later, after a route change.
    const timer = window.setInterval(measure, 300)
    window.addEventListener('resize', measure)
    return () => {
      window.clearInterval(timer)
      window.removeEventListener('resize', measure)
    }
  }, [current, pathname])

  useEffect(() => {
    if (current) cardRef.current?.focus()
  }, [current])

  const closeWelcome = (startTour: boolean) => {
    setWelcomeClosed(true)
    markWelcomeSeen()
    if (startTour) setStep(0)
  }

  let cardStyle: React.CSSProperties = {
    top: '50%',
    left: '50%',
    transform: 'translate(-50%, -50%)',
  }
  if (rect) {
    const width = Math.min(CARD_WIDTH, window.innerWidth - 2 * GAP)
    const below = rect.bottom + GAP
    const placeBelow = below + 180 < window.innerHeight
    const beside =
      rect.right + GAP + width < window.innerWidth && rect.height > 240
    cardStyle = beside
      ? { top: Math.max(GAP, rect.top), left: rect.right + GAP, width }
      : {
          top: placeBelow ? below : undefined,
          bottom: placeBelow ? undefined : window.innerHeight - rect.top + GAP,
          left: Math.min(
            Math.max(GAP, rect.left),
            window.innerWidth - width - GAP
          ),
          width,
        }
  }

  return (
    <>
      <Dialog
        open={welcomeOpen}
        onOpenChange={(open) => {
          if (!open) closeWelcome(false)
        }}
        title={t('Welcome to Wanchuan Studio')}
        description={t(
          'Take a one-minute tour of where things are. You can replay it any time from Tutorials and help.'
        )}
        contentClassName='sm:max-w-md'
        footer={
          <>
            <Button variant='outline' onClick={() => closeWelcome(false)}>
              {t('Maybe later')}
            </Button>
            <Button onClick={() => closeWelcome(true)}>
              {t('Start tour')}
            </Button>
          </>
        }
      >
        <p className='text-sm'>
          {t(
            'Create images and videos, arrange them on a canvas, and keep everything in Assets.'
          )}
        </p>
      </Dialog>
      {current && step !== null ? (
        <div className='fixed inset-0 z-50' data-slot='studio-tour'>
          {rect ? (
            <div
              aria-hidden='true'
              className='pointer-events-none absolute rounded-lg shadow-[0_0_0_9999px_rgba(0,0,0,0.55)] transition-all'
              style={{
                top: rect.top - 4,
                left: rect.left - 4,
                width: rect.width + 8,
                height: rect.height + 8,
              }}
            />
          ) : (
            <div aria-hidden='true' className='absolute inset-0 bg-black/55' />
          )}
          <div
            ref={cardRef}
            role='dialog'
            aria-modal='true'
            aria-labelledby='studio-tour-title'
            tabIndex={-1}
            className='bg-popover text-popover-foreground absolute flex max-w-[calc(100vw-1.5rem)] flex-col gap-2 rounded-lg border p-4 shadow-lg outline-none'
            style={cardStyle}
            onKeyDown={(event) => {
              if (event.key === 'Escape') setStep(null)
            }}
          >
            <p className='text-muted-foreground text-xs tabular-nums'>
              {step + 1}／{steps.length}
            </p>
            <h2 id='studio-tour-title' className='font-semibold'>
              {t(current.title)}
            </h2>
            <p className='text-sm'>{t(current.body)}</p>
            <div className='mt-1 flex items-center gap-2'>
              <Button variant='ghost' size='sm' onClick={() => setStep(null)}>
                {t('Skip')}
              </Button>
              <span className='ms-auto flex gap-2'>
                <Button
                  variant='outline'
                  size='sm'
                  disabled={step === 0}
                  onClick={() => setStep(step - 1)}
                >
                  {t('Previous')}
                </Button>
                <Button
                  size='sm'
                  onClick={() =>
                    setStep(step + 1 < steps.length ? step + 1 : null)
                  }
                >
                  {step + 1 < steps.length ? t('Next') : t('Done')}
                </Button>
              </span>
            </div>
          </div>
        </div>
      ) : null}
    </>
  )
}
