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
import { useTranslation } from 'react-i18next'

import { PublicLayout } from '@/components/layout'
import { RichContent } from '@/components/rich-content'
import { Skeleton } from '@/components/ui/skeleton'
import { useAnnouncements } from '@/features/dashboard/hooks/use-status-data'
import { toIntlLocale } from '@/i18n/languages'

import { type ChangelogMonth, groupByMonth } from './lib/group-by-month'

function MonthSection(props: { month: ChangelogMonth; locale?: string }) {
  const { t } = useTranslation()
  const monthName = props.month.date?.toLocaleDateString(props.locale, {
    year: 'numeric',
    month: 'long',
  })
  return (
    <section className='grid gap-6 border-t pt-8 sm:grid-cols-[9rem_minmax(0,1fr)] sm:gap-10 sm:pt-10'>
      <h2 className='text-lg font-semibold tracking-[-0.02em] sm:sticky sm:top-24 sm:self-start'>
        {monthName ?? t('Earlier')}
      </h2>
      <ol className='space-y-9'>
        {props.month.items.map((item, index) => (
          <li key={item.id ?? `${props.month.key}-${index}`}>
            {item.publishDate && props.month.date && (
              <time
                dateTime={item.publishDate}
                className='text-muted-foreground mb-1.5 block text-xs'
              >
                {new Date(item.publishDate).toLocaleDateString(props.locale, {
                  month: 'long',
                  day: 'numeric',
                })}
              </time>
            )}
            <RichContent
              imagePolicy='announcement'
              breaks
              content={item.content}
            />
            {item.extra && (
              <RichContent
                imagePolicy='announcement'
                breaks
                content={item.extra}
                className='text-muted-foreground mt-2'
              />
            )}
          </li>
        ))}
      </ol>
    </section>
  )
}

export function ChangelogPage() {
  const { t, i18n } = useTranslation()
  const { items, loading } = useAnnouncements()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const months = groupByMonth(items)

  return (
    <PublicLayout>
      <div className='mx-auto w-full max-w-3xl px-4 py-12 sm:px-6 sm:py-16'>
        <h1 className='text-[2rem] leading-tight font-semibold tracking-[-0.03em] sm:text-[2.5rem]'>
          {t('Changelog')}
        </h1>
        <p className='text-muted-foreground mt-2 mb-10 text-base'>
          {t('What changed on this site, month by month.')}
        </p>
        {loading && months.length === 0 && (
          <div className='space-y-4 border-t pt-8'>
            <Skeleton className='h-5 w-32' />
            <Skeleton className='h-20 w-full' />
          </div>
        )}
        {!loading && months.length === 0 && (
          <p className='text-muted-foreground border-t pt-8 text-sm'>
            {t('No announcements at this time')}
          </p>
        )}
        <div className='space-y-10'>
          {months.map((month) => (
            <MonthSection key={month.key} month={month} locale={locale} />
          ))}
        </div>
      </div>
    </PublicLayout>
  )
}
