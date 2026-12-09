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
import { zodResolver } from '@hookform/resolvers/zod'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { handleServerError } from '@/lib/handle-server-error'

import { SettingsSection } from '../components/settings-section'
import { ContentListEditor } from './content-list-editor'
import {
  useContentVisibility,
  useContentRowEditor,
  useContentRows,
} from './use-content-draft'

type FAQ = {
  id: number
  question: string
  answer: string
}

type FAQSectionProps = {
  enabled: boolean
  data: string
}

const faqSchema = z.object({
  question: z
    .string()
    .min(1, 'Question is required')
    .max(200, 'Question must be less than 200 characters'),
  answer: z
    .string()
    .min(1, 'Answer is required')
    .max(1000, 'Answer must be less than 1000 characters'),
})

type FAQFormValues = z.infer<typeof faqSchema>

const FAQ_FORM_ID = 'faq-form'

export function FAQSection({ enabled, data }: FAQSectionProps) {
  const { t } = useTranslation()
  const { updateOption, isEnabled, toggleEnabled } = useContentVisibility(
    enabled,
    'console_setting.faq_enabled'
  )
  const [faqList, setFaqList] = useContentRows<FAQ>(data)
  const [hasChanges, setHasChanges] = useState(false)

  const editor = useContentRowEditor<FAQFormValues>(faqList, setFaqList)
  const form = useForm<FAQFormValues>({
    resolver: zodResolver(faqSchema),
    defaultValues: {
      question: '',
      answer: '',
    },
  })

  const handleAdd = () => {
    editor.begin(null)
    form.reset({
      question: '',
      answer: '',
    })
  }

  const handleEdit = (faq: FAQ) => {
    editor.begin(faq)
    form.reset({
      question: faq.question,
      answer: faq.answer,
    })
  }

  const handleSubmitForm = (values: FAQFormValues) => {
    if (!editor.apply(values)) return
    setHasChanges(true)
    toast.success(
      editor.row
        ? t('FAQ updated. Click "Save Settings" to apply.')
        : t('FAQ added. Click "Save Settings" to apply.')
    )
  }

  const handleSaveAll = async () => {
    try {
      await updateOption.mutateAsync({
        key: 'console_setting.faq',
        value: JSON.stringify(faqList),
      })
      setHasChanges(false)
      toast.success(t('FAQ saved successfully'))
    } catch (error) {
      handleServerError(error, t('Failed to save FAQ'))
    }
  }

  return (
    <SettingsSection title={t('FAQ')}>
      <ContentListEditor
        rows={faqList}
        addLabel={t('Add FAQ')}
        emptyContent={t('No FAQ entries yet. Click "Add FAQ" to create one.')}
        enabled={isEnabled}
        onToggle={toggleEnabled}
        dirty={hasChanges}
        saving={updateOption.isPending}
        onAdd={handleAdd}
        onEdit={handleEdit}
        onSave={handleSaveAll}
        onRemove={(remaining, single, count) => {
          setFaqList(remaining)
          setHasChanges(true)
          toast.success(
            single
              ? t('FAQ deleted. Click "Save Settings" to apply.')
              : t('{{count}} FAQs deleted. Click "Save Settings" to apply.', {
                  count,
                })
          )
        }}
        describeRemoval={(single, count) =>
          single
            ? t('This FAQ entry will be removed from the list.')
            : t('{{count}} FAQ entries will be removed from the list.', {
                count,
              })
        }
        columns={[
          {
            id: 'question',
            header: t('Question'),
            cellClassName: 'max-w-xs truncate font-medium',
            cell: (faq) => faq.question,
          },
          {
            id: 'answer',
            header: t('Answer'),
            cellClassName: 'text-muted-foreground max-w-md truncate',
            cell: (faq) => faq.answer,
          },
        ]}
      />

      <Dialog
        open={editor.active}
        onOpenChange={editor.onOpenChange}
        title={editor.row ? t('Edit FAQ') : t('Add FAQ')}
        description={t('Create or update frequently asked questions for users')}
        contentClassName='max-w-2xl'
        contentHeight='auto'
        bodyClassName='space-y-4'
        footer={
          <>
            <Button type='button' variant='outline' onClick={editor.close}>
              {t('Cancel')}
            </Button>
            <Button type='submit' form={FAQ_FORM_ID}>
              {editor.row ? t('Update') : t('Add')}
            </Button>
          </>
        }
      >
        <Form {...form}>
          <form
            id={FAQ_FORM_ID}
            onSubmit={form.handleSubmit(handleSubmitForm)}
            className='space-y-4'
          >
            <FormField
              control={form.control}
              name='question'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Question')}</FormLabel>
                  <FormControl>
                    <Input
                      placeholder={t('How to reset my quota?')}
                      {...field}
                    />
                  </FormControl>
                  <FormDescription>
                    {t('Maximum 200 characters')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='answer'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Answer')}</FormLabel>
                  <FormControl>
                    <Textarea
                      placeholder={t(
                        'Visit Settings → General and adjust quota options...'
                      )}
                      rows={8}
                      {...field}
                    />
                  </FormControl>
                  <FormDescription>
                    {t('Maximum 1000 characters. Supports Markdown and HTML.')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          </form>
        </Form>
      </Dialog>
    </SettingsSection>
  )
}
