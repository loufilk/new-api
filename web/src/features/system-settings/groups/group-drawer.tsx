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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useId, useMemo, useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import {
  sideDrawerContentClassName,
  sideDrawerFooterClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
  SideDrawerSection,
  SideDrawerSectionHeader,
} from '@/components/drawer-layout'
import { Alert, AlertDescription } from '@/components/ui/alert'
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
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { groupCatalogBadges } from '@/features/pricing/lib/group-catalog-badges'
import { handleServerError } from '@/lib/handle-server-error'
import { cn } from '@/lib/utils'

import { SettingsSwitchField } from '../components/settings-form-layout'
import {
  AccountChips,
  AccountPicker,
  type AccountChoice,
} from './account-picker'
import {
  isGroupConflict,
  refreshGroups,
  saveGroup,
  savePublicLines,
  type GroupsData,
} from './api'
import {
  createGroupSchema,
  toFormValues,
  toGroupSettings,
  toPublicLine,
  type GroupFormValues,
} from './group-form'
import { catalogPlatforms } from './group-platforms'

type GroupDrawerProps = {
  /** undefined creates a new group. */
  name?: string
  data: GroupsData
  accounts: AccountChoice[]
  /** Reads the groups again after another administrator changed them. */
  reload: () => Promise<GroupsData | undefined>
  onClose: () => void
}

export function GroupDrawer(props: GroupDrawerProps) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const formId = useId()
  const creating = props.name === undefined
  const [data, setData] = useState(props.data)
  const [notice, setNotice] = useState('')
  const [confirm, setConfirm] = useState<'access' | 'discard'>()
  const group = data.groups.find(({ name }) => name === props.name)
  const usage = props.name ? data.usage?.[props.name] : undefined
  const schema = useMemo(
    () =>
      createGroupSchema(t, {
        creating,
        takenIds: data.groups.map(({ name }) => name),
      }),
    [creating, data.groups, t]
  )
  const form = useForm<GroupFormValues>({
    resolver: zodResolver(schema),
    defaultValues: toFormValues(
      group,
      props.name ? data.public_lines[props.name] : undefined,
      props.accounts
    ),
  })
  const { isDirty, dirtyFields } = form.formState
  const values = useWatch({ control: form.control }) as GroupFormValues
  const accessChanged = !creating && values.access !== group?.access
  const title = group?.label || props.name || ''

  const save = useMutation({
    mutationFn: async (next: GroupFormValues) => {
      const settings = toGroupSettings(next)
      const before = new Set(props.accounts.map(({ id }) => id))
      const after = new Set(next.accounts.map(({ id }) => id))
      const granted = next.access === 'granted'
      const revision = await saveGroup({
        ...settings,
        revision: data.revision,
        create: creating,
        grant_users: granted ? [...after].filter((id) => !before.has(id)) : [],
        revoke_users: granted ? [...before].filter((id) => !after.has(id)) : [],
      })
      const line = toPublicLine(next)
      const published = data.public_lines[settings.name]
      const lineChanged =
        dirtyFields.visitors ||
        dirtyFields.visitor_name ||
        dirtyFields.visitor_model ||
        dirtyFields.publish_health ||
        (published && (dirtyFields.sort_order || dirtyFields.badges))
      // Closing a group to the public already withdraws its visitor listing.
      if (!lineChanged || next.access !== 'everyone') return true
      const { [settings.name]: _, ...others } = data.public_lines
      const lines = line ? { ...others, [settings.name]: line } : others
      try {
        await savePublicLines({
          revision,
          groups: Object.fromEntries(
            Object.entries(lines).map(([name, item]) => [
              name,
              {
                label: item.label,
                sort_order: item.sort_order,
                badges: item.badges,
                representative_model: item.representative_model,
                publish_health: item.publish_health,
              },
            ])
          ),
        })
        return true
      } catch {
        return false
      }
    },
    onSuccess: async (visitorsSaved) => {
      await refreshGroups(client)
      if (visitorsSaved) toast.success(t('Group saved.'))
      else {
        toast.error(
          t(
            'The group was saved, but it is not shown to visitors. The public name must be unique and the model must be available in this group.'
          )
        )
      }
      props.onClose()
    },
    onError: async (error) => {
      if (!isGroupConflict(error)) {
        handleServerError(error, t('Failed to save the group.'))
        return
      }
      const latest = await props.reload()
      const current = latest?.groups.find(({ name }) => name === props.name)
      if (!latest || (!creating && !current)) {
        setNotice(t('This group no longer exists. Close this panel.'))
        return
      }
      setData(latest)
      form.reset(
        toFormValues(
          current,
          props.name ? latest.public_lines[props.name] : undefined,
          props.accounts
        ),
        { keepDirtyValues: true }
      )
      setNotice(
        t(
          'Another administrator changed the groups. The latest values are loaded and your own edits are kept. Check them and save again.'
        )
      )
    },
  })

  const submit = form.handleSubmit((next) => {
    setNotice('')
    if (accessChanged) setConfirm('access')
    else save.mutate(next)
  })
  const close = () => {
    if (save.isPending) return
    if (isDirty) setConfirm('discard')
    else props.onClose()
  }

  const accessOptions = [
    {
      value: 'everyone',
      label: t('Everyone'),
      description: t('Any account can choose this group for an API key.'),
    },
    {
      value: 'granted',
      label: t('Authorized accounts only'),
      description: t('Hidden from everyone except the accounts you add here.'),
    },
    {
      value: 'assigned',
      label: t('Not selectable'),
      description: t(
        'Only accounts whose own group is this one can use it, for example after buying a plan.'
      ),
    },
  ] as const

  return (
    <Sheet open onOpenChange={(open) => !open && close()}>
      <SheetContent className={sideDrawerContentClassName('sm:max-w-[600px]')}>
        <SheetHeader className={sideDrawerHeaderClassName('pe-12 sm:pe-12')}>
          <SheetTitle className='[overflow-wrap:anywhere]'>
            {creating ? t('Add group') : title}
          </SheetTitle>
          <SheetDescription className='[overflow-wrap:anywhere]'>
            {creating
              ? t('Everything about one group is set here and saved together.')
              : `${t('Group ID')}: ${props.name}`}
          </SheetDescription>
        </SheetHeader>
        <Form {...form}>
          <form
            id={formId}
            onSubmit={(event) => void submit(event)}
            className={sideDrawerFormClassName()}
          >
            {notice && (
              <Alert>
                <AlertDescription>{notice}</AlertDescription>
              </Alert>
            )}
            <SideDrawerSection>
              {creating && (
                <FormField
                  control={form.control}
                  name='name'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Group ID')}</FormLabel>
                      <FormControl>
                        <Input {...field} autoComplete='off' maxLength={64} />
                      </FormControl>
                      <FormDescription>
                        {t(
                          'Used by channels, API keys and accounts. Customers see the display name instead.'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              )}
              <FormField
                control={form.control}
                name='label'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Display name')}</FormLabel>
                    <FormControl>
                      <Input
                        {...field}
                        maxLength={64}
                        placeholder={t('Shows the group ID when empty')}
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <FormField
                control={form.control}
                name='description'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Description for customers')}</FormLabel>
                    <FormControl>
                      <Textarea {...field} rows={2} maxLength={240} />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <div className='grid grid-cols-2 gap-4'>
                <FormField
                  control={form.control}
                  name='ratio'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Rate multiplier')}</FormLabel>
                      <FormControl>
                        <Input {...field} inputMode='decimal' />
                      </FormControl>
                      <FormDescription>
                        {t('Model price × this number. 0 is free.')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name='topup_ratio'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Top-up ratio')}</FormLabel>
                      <FormControl>
                        <Input
                          {...field}
                          inputMode='decimal'
                          placeholder={t('Not set')}
                        />
                      </FormControl>
                      <FormDescription>
                        {t('Recharge price for accounts in this group.')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </div>
            </SideDrawerSection>

            <SideDrawerSection>
              <SideDrawerSectionHeader title={t('Who can use it')} />
              <FormField
                control={form.control}
                name='access'
                render={({ field }) => (
                  <FormItem>
                    <FormControl>
                      <RadioGroup
                        value={field.value}
                        onValueChange={field.onChange}
                        aria-label={t('Who can use it')}
                      >
                        {accessOptions.map((option) => (
                          <label
                            key={option.value}
                            className='has-data-checked:border-primary flex cursor-pointer items-start gap-3 rounded-lg border p-3 has-data-disabled:cursor-not-allowed has-data-disabled:opacity-60'
                          >
                            <RadioGroupItem
                              className='mt-0.5'
                              value={option.value}
                              aria-label={option.label}
                              disabled={
                                option.value === 'granted' &&
                                values.name === 'default'
                              }
                            />
                            <span className='min-w-0 space-y-0.5'>
                              <span className='block text-sm font-medium'>
                                {option.label}
                              </span>
                              <span className='text-muted-foreground block text-xs leading-5'>
                                {option.description}
                              </span>
                            </span>
                          </label>
                        ))}
                      </RadioGroup>
                    </FormControl>
                  </FormItem>
                )}
              />
              {values.access === 'granted' && (
                <FormField
                  control={form.control}
                  name='accounts'
                  render={({ field }) => (
                    <div className='space-y-3'>
                      <AccountChips
                        accounts={field.value}
                        onRemove={(id) =>
                          field.onChange(
                            field.value.filter((account) => account.id !== id)
                          )
                        }
                      />
                      <AccountPicker
                        excluded={field.value.map(({ id }) => id)}
                        onPick={(account) =>
                          field.onChange([...field.value, account])
                        }
                      />
                    </div>
                  )}
                />
              )}
            </SideDrawerSection>

            <SideDrawerSection>
              <SideDrawerSectionHeader
                title={t('Marketplace display')}
                description={t('Appearance only. Does not change prices.')}
              />
              <div className='grid grid-cols-2 gap-4 sm:grid-cols-3'>
                <FormField
                  control={form.control}
                  name='platform'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Platform')}</FormLabel>
                      <FormControl>
                        <NativeSelect {...field} className='w-full'>
                          {catalogPlatforms.map(([key, label]) => (
                            <NativeSelectOption key={key} value={key}>
                              {t(label)}
                            </NativeSelectOption>
                          ))}
                        </NativeSelect>
                      </FormControl>
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name='icon'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Icon')}</FormLabel>
                      <FormControl>
                        <NativeSelect {...field} className='w-full'>
                          <NativeSelectOption value=''>
                            {t('Same as platform')}
                          </NativeSelectOption>
                          {catalogPlatforms
                            .filter(([key]) => key !== '')
                            .map(([key, label]) => (
                              <NativeSelectOption key={key} value={key}>
                                {t(label)}
                              </NativeSelectOption>
                            ))}
                        </NativeSelect>
                      </FormControl>
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name='sort_order'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Display order')}</FormLabel>
                      <FormControl>
                        <Input
                          {...field}
                          type='number'
                          step={1}
                          value={Number.isNaN(field.value) ? '' : field.value}
                          onChange={(event) =>
                            field.onChange(event.target.valueAsNumber)
                          }
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </div>
              <FormField
                control={form.control}
                name='badges'
                render={({ field }) => (
                  <fieldset className='space-y-2'>
                    <legend className='text-sm font-medium'>
                      {t('Badges')}
                    </legend>
                    <div className='flex flex-wrap gap-2'>
                      {Object.entries(groupCatalogBadges).map(([id, badge]) => {
                        const selected = field.value.includes(id)
                        return (
                          <Button
                            key={id}
                            type='button'
                            size='sm'
                            variant='outline'
                            aria-pressed={selected}
                            className={cn(
                              selected &&
                                'border-primary text-primary hover:text-primary'
                            )}
                            onClick={() =>
                              field.onChange(
                                selected
                                  ? field.value.filter((item) => item !== id)
                                  : [...field.value, id]
                              )
                            }
                          >
                            <badge.icon aria-hidden='true' />
                            {t(badge.label)}
                          </Button>
                        )
                      })}
                    </div>
                  </fieldset>
                )}
              />
              {values.access === 'everyone' && (
                <>
                  <FormField
                    control={form.control}
                    name='visitors'
                    render={({ field }) => (
                      <FormItem className='flex items-center justify-between gap-4'>
                        <div className='space-y-0.5'>
                          <FormLabel>{t('Show to visitors')}</FormLabel>
                          <FormDescription>
                            {t('People who have not signed in can see it too.')}
                          </FormDescription>
                        </div>
                        <FormControl>
                          <Switch
                            checked={field.value}
                            onCheckedChange={field.onChange}
                          />
                        </FormControl>
                      </FormItem>
                    )}
                  />
                  {values.visitors && (
                    <div className='grid gap-4 sm:grid-cols-2'>
                      <FormField
                        control={form.control}
                        name='visitor_name'
                        render={({ field }) => (
                          <FormItem>
                            <FormLabel>{t('Public name')}</FormLabel>
                            <FormControl>
                              <Input {...field} maxLength={64} />
                            </FormControl>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                      <FormField
                        control={form.control}
                        name='visitor_model'
                        render={({ field }) => (
                          <FormItem>
                            <FormLabel>
                              {t('Health measured on model')}
                            </FormLabel>
                            <FormControl>
                              <Input
                                {...field}
                                maxLength={128}
                                placeholder={t('Empty hides health')}
                              />
                            </FormControl>
                          </FormItem>
                        )}
                      />
                      <FormField
                        control={form.control}
                        name='publish_health'
                        render={({ field }) => (
                          <SettingsSwitchField
                            className='sm:col-span-2'
                            controlId={`${formId}-publish-health`}
                            label={t('Show health to visitors')}
                            checked={
                              field.value && !!values.visitor_model?.trim()
                            }
                            disabled={!values.visitor_model?.trim()}
                            onCheckedChange={field.onChange}
                          />
                        )}
                      />
                    </div>
                  )}
                </>
              )}
            </SideDrawerSection>
          </form>
        </Form>
        <SheetFooter className={sideDrawerFooterClassName()}>
          <Button variant='outline' onClick={close} disabled={save.isPending}>
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form={formId}
            disabled={save.isPending || (!creating && !isDirty)}
          >
            {save.isPending ? t('Saving...') : t('Save')}
          </Button>
        </SheetFooter>
      </SheetContent>
      <ConfirmDialog
        open={confirm === 'access'}
        onOpenChange={(open) => !open && setConfirm(undefined)}
        title={t('Change who can use this group?')}
        desc={
          <div className='space-y-2'>
            <p>
              {t(
                'API keys of accounts that lose access stop working in this group (error 403).'
              )}
            </p>
            {usage && (
              <p>
                {t('API keys set to this group now: {{count}}', {
                  count: usage.keys,
                })}
              </p>
            )}
            {group?.access === 'granted' && props.accounts.length > 0 && (
              <p>
                {t('Authorizations that will be removed: {{count}}', {
                  count: props.accounts.length,
                })}
              </p>
            )}
          </div>
        }
        confirmText={t('Save')}
        handleConfirm={() => {
          setConfirm(undefined)
          save.mutate(form.getValues())
        }}
      />
      <ConfirmDialog
        open={confirm === 'discard'}
        onOpenChange={(open) => !open && setConfirm(undefined)}
        title={t('Discard your changes?')}
        desc={t('This group has edits that were not saved.')}
        confirmText={t('Discard')}
        destructive
        handleConfirm={props.onClose}
      />
    </Sheet>
  )
}
