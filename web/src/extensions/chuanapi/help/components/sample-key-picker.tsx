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
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { fetchTokenKey, getApiKeys } from '@/features/keys/api'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import { useSampleKeyStore } from '../lib/sample-key'

/** Lets a signed-in customer copy samples that already contain their key. */
export function SampleKeyPicker() {
  const { t } = useTranslation()
  const id = useId()
  const owner = useAuthStore((state) => state.auth.user?.id)
  const { key, setKey } = useSampleKeyStore()
  const [loading, setLoading] = useState(false)
  const query = useQuery({
    queryKey: ['help-sample-keys', owner],
    enabled: owner !== undefined,
    staleTime: 60_000,
    queryFn: () => getApiKeys({ p: 1, size: 100, status: [1] }),
  })
  if (owner === undefined || !query.data?.success) return null
  const keys = query.data.data?.items ?? []

  const choose = async (value: string) => {
    setKey(null)
    if (!value) return
    const keyId = Number(value)
    setLoading(true)
    try {
      const result = await fetchTokenKey(keyId)
      if (useAuthStore.getState().auth.user?.id !== owner) return
      if (result.success && result.data?.key) {
        setKey({ id: keyId, owner, secret: `sk-${result.data.key}` })
      } else {
        handleServerError(result, t('Could not load this key.'))
      }
    } catch (error) {
      handleServerError(error, t('Could not load this key.'))
    } finally {
      setLoading(false)
    }
  }

  return (
    <div className='bg-card shadow-surface not-prose my-6 flex flex-wrap items-center gap-x-4 gap-y-3 rounded-2xl p-4'>
      <div className='min-w-0 flex-1 basis-56'>
        <Label htmlFor={id}>{t('Copy the examples with my key')}</Label>
        <p className='text-muted-foreground mt-1 text-sm'>
          {t('The page shows it masked. Only what you copy has the full key.')}
        </p>
      </div>
      {keys.length > 0 ? (
        <NativeSelect
          id={id}
          className='w-full sm:w-56'
          disabled={loading}
          value={key?.owner === owner ? String(key.id) : ''}
          onChange={(event) => void choose(event.target.value)}
        >
          <NativeSelectOption value=''>
            {t('Do not fill in')}
          </NativeSelectOption>
          {keys.map((item) => (
            <NativeSelectOption key={item.id} value={String(item.id)}>
              {item.name}
            </NativeSelectOption>
          ))}
        </NativeSelect>
      ) : (
        <Button
          size='sm'
          nativeButton={false}
          render={<Link to='/keys' search={{ create: true }} />}
        >
          {t('Create API Key')}
        </Button>
      )}
    </div>
  )
}
