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
import { create } from 'zustand'

import { useAuthStore } from '@/stores/auth-store'

export type SampleKey = { id: number; owner: number; secret: string }

/** Held in memory only, so a reload or another account never sees it. */
export const useSampleKeyStore = create<{
  key: SampleKey | null
  setKey: (key: SampleKey | null) => void
}>((set) => ({ key: null, setKey: (key) => set({ key }) }))

function maskSampleKey(secret: string): string {
  return `${secret.slice(0, 6)}••••••••${secret.slice(-4)}`
}

/** Puts a key where a sample reads it from the environment. */
export function fillSampleKey(code: string, value: string): string {
  return code
    .replaceAll('os.environ["WANCHUAN_API_KEY"]', () => `"${value}"`)
    .replaceAll('process.env.WANCHUAN_API_KEY', () => `"${value}"`)
    .replaceAll('$env:WANCHUAN_API_KEY = "', () => '\u0000')
    .replaceAll('$env:WANCHUAN_API_KEY', () => value)
    .replaceAll('\u0000', () => '$env:WANCHUAN_API_KEY = "')
    .replaceAll('$WANCHUAN_API_KEY', () => value)
    .replaceAll('YOUR_WANCHUAN_API_KEY', () => value)
    .replaceAll('替换为控制台创建的密钥', () => value)
}

/** What to show on the page, and how to turn it into what gets copied. */
export function useSampleKey() {
  const owner = useAuthStore((state) => state.auth.user?.id)
  const key = useSampleKeyStore((state) => state.key)
  const secret = key && key.owner === owner ? key.secret : null
  const masked = secret ? maskSampleKey(secret) : null
  return {
    show: (code: string) => (masked ? fillSampleKey(code, masked) : code),
    reveal: (shown: string) =>
      masked && secret ? shown.replaceAll(masked, () => secret) : shown,
  }
}
