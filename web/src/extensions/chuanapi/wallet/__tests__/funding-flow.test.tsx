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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterContextProvider,
} from '@tanstack/react-router'
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import type { ReactElement } from 'react'
import { I18nextProvider } from 'react-i18next'
import { beforeAll, beforeEach, describe, expect, test, vi } from 'vitest'

import { mockTransferLocks } from '@/extensions/chuanapi/wallet/__tests__/mock-transfer-locks'
import en from '@/i18n/locales/en.json'
import { api, getSelf } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import {
  calculateAmount,
  getAffiliateCode,
  getReferralRewards,
  getTopupInfo,
  getWalletSummary,
  redeemTopupCode,
  requestPayment,
} from '../api'
import { ReferralPanel } from '../components/referral-panel'
import { Wallet } from '../index'
import type {
  ReferralCommissionPage,
  TopupInfo,
  UserWalletData,
  WalletSummary,
} from '../types'

vi.mock('@/hooks/use-status', () => ({
  useStatus: () => ({
    status: { price: 7.3 },
    loading: false,
    error: null,
  }),
}))

vi.mock('@/hooks/use-system-config', () => ({
  useSystemConfig: () => ({
    currency: { quotaDisplayType: 'USD', usdExchangeRate: 1 },
    loading: false,
    logoLoaded: true,
  }),
}))

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  getSelf: vi.fn(),
}))

vi.mock('../api', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  getTopupInfo: vi.fn(),
  calculateAmount: vi.fn(),
  requestPayment: vi.fn(),
  redeemTopupCode: vi.fn(),
  getWalletSummary: vi.fn(),
  getAffiliateCode: vi.fn(),
  getReferralRewards: vi.fn(),
}))

vi.mock('../components/ledger-table', () => ({
  LedgerTable: () => null,
}))

const walletUser: UserWalletData = {
  id: 7,
  username: 'wallet-user',
  quota: 1_000_000,
  used_quota: 250_000,
  request_count: 42,
  aff_count: 2,
  aff_quota: 1_000_000,
  aff_history_quota: 3_000_000,
  group: 'default',
}

const walletSummary: WalletSummary = {
  referral_available_quota: 1_000_000,
  referral_total_quota: 3_000_000,
  referral_invite_count: 2,
  total: 1_200_000,
  paid: 800_000,
  bonus: 200_000,
  reward: 200_000,
  rules: {
    signup_bonus_enabled: false,
    signup_bonus_quota: 0,
    referral_bonus_enabled: true,
    referral_bonus_rate: 0.05,
  },
}

const referralRewards: ReferralCommissionPage = {
  available_quota: 1_000_000,
  items: [
    {
      id: 1,
      source_user_id: 9,
      source_name: 'a***',
      paid_quota: 1_000_000,
      reward_quota: 50_000,
      reversed_quota: 0,
      status: 'released',
      matures_at: 0,
      rate: 0.05,
      created_at: 1735689600,
    },
  ],
  total: 1,
}

const onlineTopupInfo: TopupInfo = {
  payment_compliance_confirmed: true,
  enable_online_topup: true,
  enable_stripe_topup: false,
  enable_redemption: true,
  pay_methods: [
    { name: 'Epay', type: 'epay', min_topup: 10 },
    { name: 'Alipay', type: 'alipay', min_topup: 10 },
  ],
  min_topup: 10,
  stripe_min_topup: 5,
  amount_options: [10, 50, 100],
  discount: {},
}

const testI18n = createInstance()

beforeAll(async () => {
  await testI18n.init({
    lng: 'en',
    fallbackLng: 'en',
    resources: { en: { translation: en.translation } },
    interpolation: { escapeValue: false },
  })
})

function renderPage(page: ReactElement) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const router = createRouter({
    routeTree: createRootRoute(),
    history: createMemoryHistory({ initialEntries: ['/wallet'] }),
  })
  const view = render(
    <I18nextProvider i18n={testI18n}>
      <RouterContextProvider router={router}>
        <QueryClientProvider client={queryClient}>{page}</QueryClientProvider>
      </RouterContextProvider>
    </I18nextProvider>
  )
  return { ...view, queryClient }
}
const renderWallet = () => renderPage(<Wallet />)
/** The rewards of an agent, on the agent page. */
const renderRewards = () => renderPage(<ReferralPanel />)

describe('wallet funding flow', () => {
  beforeEach(() => {
    mockTransferLocks()
    vi.spyOn(api, 'request')
    sessionStorage.clear()
    useAuthStore.getState().auth.setUser({ ...walletUser, role: 1 })
    vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true },
    })
    vi.mocked(getSelf).mockResolvedValue({ success: true, data: walletUser })
    vi.mocked(getWalletSummary).mockResolvedValue({
      success: true,
      data: walletSummary,
    })
    vi.mocked(getAffiliateCode).mockResolvedValue({
      success: true,
      data: 'wallet-aff',
    })
    vi.mocked(getReferralRewards).mockResolvedValue({
      success: true,
      data: referralRewards,
    })
    vi.mocked(calculateAmount).mockResolvedValue({
      success: true,
      data: '73',
      epay_gateway: 'a'.repeat(32),
    })
  })

  test('hides payment methods and the redemption input when topup info fails to load', async () => {
    vi.mocked(getTopupInfo).mockResolvedValue({
      success: false,
      message: 'topup unavailable',
    })

    renderWallet()

    expect(
      await screen.findByText(
        'Online topup is not enabled. Please use redemption code or contact administrator.'
      )
    ).toBeInTheDocument()

    expect(
      screen.queryByRole('button', { name: 'Epay' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Alipay' })
    ).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Custom Amount')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Have a Code?')).not.toBeInTheDocument()
    expect(
      screen.getByText(
        'Redemption codes are disabled until the administrator confirms compliance terms.'
      )
    ).toBeInTheDocument()
  })

  test('shows a financial error state instead of zero balances when wallet summary fails', async () => {
    vi.mocked(getTopupInfo).mockResolvedValue({
      success: true,
      data: onlineTopupInfo,
    })
    vi.mocked(getWalletSummary).mockResolvedValue({
      success: false,
      message: 'wallet unavailable',
    })

    const { container } = renderWallet()

    expect(
      (await screen.findAllByText('Oops! Something went wrong'))[0]
    ).toBeInTheDocument()
    expect(container.querySelector('[data-wallet-stat="balance"]')).toBeNull()
    expect(
      screen.getAllByRole('button', { name: 'Retry' }).length
    ).toBeGreaterThan(0)
  })

  test('shows amount, payment methods, and redemption input when online topup and redemption are enabled', async () => {
    vi.mocked(getTopupInfo).mockResolvedValue({
      success: true,
      data: onlineTopupInfo,
    })

    renderWallet()

    const amountInput = await screen.findByLabelText('Custom Amount')
    await waitFor(() => expect(amountInput).toHaveDisplayValue('10'))

    expect(screen.getByRole('region', { name: 'Add Funds' })).toContainElement(
      amountInput
    )
    expect(screen.getByLabelText('Have a Code?')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Redeem' })).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Epay' })).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Alipay' })).toBeEnabled()
    expect(screen.getByRole('button', { name: /^50 Pay/ })).toBeInTheDocument()

    await waitFor(() =>
      expect(calculateAmount).toHaveBeenCalledWith({ amount: 10 })
    )
  })

  test('leaves invitation rewards to their own page', async () => {
    vi.mocked(getTopupInfo).mockResolvedValue({
      success: true,
      data: onlineTopupInfo,
    })
    renderWallet()
    await screen.findByLabelText('Custom Amount')
    expect(
      screen.getByRole('link', { name: 'Invite friends to earn extra rewards' })
    ).toHaveAttribute('href', '/affiliate')
    expect(screen.queryByLabelText('Invitation Link')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Transfer to Balance' })
    ).not.toBeInTheDocument()
    expect(getReferralRewards).not.toHaveBeenCalled()
  })

  test('opens the payment confirm dialog and submits the selected method with the entered amount', async () => {
    vi.mocked(getTopupInfo).mockResolvedValue({
      success: true,
      data: onlineTopupInfo,
    })
    vi.mocked(requestPayment).mockResolvedValue({
      success: true,
      data: { out_trade_no: `EI${'A'.repeat(26)}` },
      trade_no: `EI${'A'.repeat(26)}`,
      order_status: 'pending',
      url: 'https://pay.example.com/submit',
    })
    // jsdom cannot submit real payment forms; the redirect target itself is
    // covered by the requestPayment assertion below.
    vi.spyOn(HTMLFormElement.prototype, 'submit').mockImplementation(() => {})

    renderWallet()

    const epayButton = await screen.findByRole('button', { name: 'Epay' })
    await waitFor(() => expect(epayButton).toBeEnabled())
    await userEvent.setup().click(epayButton)

    const dialog = await screen.findByRole('alertdialog')
    expect(within(dialog).getByText('Epay')).toBeInTheDocument()

    const summaryCallsBeforeConfirm =
      vi.mocked(getWalletSummary).mock.calls.length
    await userEvent
      .setup()
      .click(within(dialog).getByRole('button', { name: 'Confirm Payment' }))

    await waitFor(() => {
      expect(requestPayment).toHaveBeenCalledWith(
        {
          amount: 10,
          payment_method: 'epay',
          expected_minor: 7300,
          intent_id: expect.any(String),
        },
        expect.any(Number)
      )
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
      expect(vi.mocked(getWalletSummary).mock.calls.length).toBe(
        summaryCallsBeforeConfirm + 1
      )
    })
  })

  test('clears the redemption code and refreshes user and wallet summary after a successful redemption', async () => {
    vi.mocked(getTopupInfo).mockResolvedValue({
      success: true,
      data: onlineTopupInfo,
    })
    vi.mocked(redeemTopupCode).mockResolvedValue({
      success: true,
      data: 500_000,
    })

    renderWallet()

    const codeInput = await screen.findByLabelText('Have a Code?')
    await userEvent.setup().type(codeInput, 'WELCOME-10')

    const selfCallsBeforeRedeem = vi.mocked(getSelf).mock.calls.length
    const summaryCallsBeforeRedeem =
      vi.mocked(getWalletSummary).mock.calls.length

    await userEvent
      .setup()
      .click(screen.getByRole('button', { name: 'Redeem' }))

    await waitFor(() => {
      expect(redeemTopupCode).toHaveBeenCalledWith({ key: 'WELCOME-10' })
      expect(codeInput).toHaveDisplayValue('')
      expect(vi.mocked(getSelf).mock.calls.length).toBeGreaterThan(
        selfCallsBeforeRedeem
      )
      expect(vi.mocked(getWalletSummary).mock.calls.length).toBe(
        summaryCallsBeforeRedeem + 1
      )
    })
  })

  test('refreshes balances when the wallet becomes visible again and removes listeners on unmount', async () => {
    vi.mocked(getTopupInfo).mockResolvedValue({
      success: true,
      data: onlineTopupInfo,
    })
    const visibilityState = vi.spyOn(document, 'visibilityState', 'get')
    visibilityState.mockReturnValue('visible')

    const view = renderWallet()
    await screen.findByLabelText('Custom Amount')

    const initialSelfCalls = vi.mocked(getSelf).mock.calls.length
    const initialSummaryCalls = vi.mocked(getWalletSummary).mock.calls.length
    window.dispatchEvent(new Event('focus'))

    await waitFor(() => {
      expect(vi.mocked(getSelf).mock.calls.length).toBe(initialSelfCalls + 1)
      expect(vi.mocked(getWalletSummary).mock.calls.length).toBe(
        initialSummaryCalls + 1
      )
    })

    visibilityState.mockReturnValue('hidden')
    document.dispatchEvent(new Event('visibilitychange'))
    expect(vi.mocked(getSelf).mock.calls.length).toBe(initialSelfCalls + 1)

    visibilityState.mockReturnValue('visible')
    document.dispatchEvent(new Event('visibilitychange'))
    await waitFor(() => {
      expect(vi.mocked(getSelf).mock.calls.length).toBe(initialSelfCalls + 2)
      expect(vi.mocked(getWalletSummary).mock.calls.length).toBe(
        initialSummaryCalls + 2
      )
    })

    view.unmount()
    window.dispatchEvent(new Event('focus'))
    expect(vi.mocked(getSelf).mock.calls.length).toBe(initialSelfCalls + 2)
    visibilityState.mockRestore()
  })

  test('keeps the redemption input hidden when the backend does not enable redemption', async () => {
    vi.mocked(getTopupInfo).mockResolvedValue({
      success: true,
      data: { ...onlineTopupInfo, enable_redemption: false },
    })

    renderWallet()

    const amountInput = await screen.findByLabelText('Custom Amount')
    await waitFor(() => expect(amountInput).toHaveDisplayValue('10'))
    expect(screen.getByRole('button', { name: 'Epay' })).toBeEnabled()
    expect(screen.queryByLabelText('Have a Code?')).not.toBeInTheDocument()
    expect(
      screen.getByText(
        'Redemption codes are disabled until the administrator confirms compliance terms.'
      )
    ).toBeInTheDocument()
  })

  let refreshWallet = async () => {}
  async function openTransfer() {
    vi.mocked(getTopupInfo).mockResolvedValue({
      success: true,
      data: onlineTopupInfo,
    })
    const { queryClient } = renderRewards()
    refreshWallet = () =>
      queryClient.invalidateQueries({ queryKey: ['wallet'] })
    await userEvent.click(
      await screen.findByRole('button', { name: 'Transfer to Balance' })
    )
    const dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('Transfer Amount'), {
      target: { value: '1' },
    })
    return dialog
  }

  const transferCalls = () =>
    vi
      .mocked(api.post)
      .mock.calls.filter(([url]) => url === '/api/user/aff_transfer')

  test('released rewards transfer with one stable key and refresh both wallet views', async () => {
    const dialog = await openTransfer()
    await userEvent.click(
      within(dialog).getByRole('button', { name: 'Transfer' })
    )
    await waitFor(() => expect(transferCalls()).toHaveLength(1))
    expect(transferCalls()[0]).toEqual([
      '/api/user/aff_transfer',
      { quota: 500000, expected_user_id: walletUser.id },
      expect.objectContaining({
        headers: { 'Idempotency-Key': expect.any(String) },
      }),
    ])
    expect(
      vi.mocked(api.post).mock.calls.filter(([url]) => url === '/api/verify')
    ).toHaveLength(0)
    expect(api.request).not.toHaveBeenCalled()
    await waitFor(() =>
      expect(vi.mocked(getWalletSummary).mock.calls.length).toBeGreaterThan(1)
    )
  })
  test('lost transfer response keeps the dialog open and reuses its key on explicit retry', async () => {
    vi.mocked(api.post)
      .mockRejectedValueOnce(new Error('Synthetic response lost'))
      .mockResolvedValue({ data: { success: true, data: {} } })
    const dialog = await openTransfer()
    await userEvent.click(
      within(dialog).getByRole('button', { name: 'Transfer' })
    )
    await waitFor(() => expect(transferCalls()).toHaveLength(1))
    expect(screen.getByRole('dialog')).toBeVisible()
    await waitFor(() =>
      expect(
        within(dialog).getByRole('button', { name: 'Retry transfer' })
      ).toBeEnabled()
    )
    await userEvent.click(
      within(dialog).getByRole('button', { name: 'Retry transfer' })
    )
    await waitFor(() => expect(transferCalls()).toHaveLength(2))
    expect(transferCalls()[0][2]?.headers).toEqual(
      transferCalls()[1][2]?.headers
    )
    expect(api.request).not.toHaveBeenCalled()
  })
  test('reopening a failed transfer retains the same business key for the same amount', async () => {
    vi.mocked(api.post).mockRejectedValue(
      new Error('Synthetic connection lost')
    )
    const dialog = await openTransfer()
    await userEvent.click(
      within(dialog).getByRole('button', { name: 'Transfer' })
    )
    await waitFor(() => expect(transferCalls()).toHaveLength(1))
    await userEvent.click(
      within(dialog).getByRole('button', { name: 'Cancel' })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Transfer to Balance' })
    )
    const reopened = await screen.findByRole('dialog')
    fireEvent.change(within(reopened).getByLabelText('Transfer Amount'), {
      target: { value: '1' },
    })
    await userEvent.click(
      within(reopened).getByRole('button', { name: 'Retry transfer' })
    )
    await waitFor(() => expect(transferCalls()).toHaveLength(2))
    expect(transferCalls()[0][2]?.headers).toEqual(
      transferCalls()[1][2]?.headers
    )
  })
  test('duplicate clicks cannot submit a pending transfer twice', async () => {
    let finish: ((value: { data: { success: boolean } }) => void) | undefined
    vi.mocked(api.post).mockImplementation(
      () =>
        new Promise((resolve) => {
          finish = resolve
        })
    )
    const dialog = await openTransfer()
    const button = within(dialog).getByRole('button', { name: 'Transfer' })
    fireEvent.click(button)
    fireEvent.click(button)
    await waitFor(() => expect(transferCalls()).toHaveLength(1))
    expect(button).toBeDisabled()
    await act(async () => {
      finish?.({ data: { success: true } })
    })
  })
  test('transfer bounds use only available released rewards and reject zero or overdraw', async () => {
    const dialog = await openTransfer()
    const input = within(dialog).getByLabelText('Transfer Amount')
    const button = within(dialog).getByRole('button', { name: 'Transfer' })
    fireEvent.change(input, { target: { value: '0' } })
    expect(button).toBeDisabled()
    fireEvent.change(input, { target: { value: '3' } })
    expect(button).toBeDisabled()
    fireEvent.change(input, { target: { value: '0.5' } })
    expect(button).toBeEnabled()
    fireEvent.click(button)
    await waitFor(() => expect(transferCalls()).toHaveLength(1))
    expect(transferCalls()[0][1]).toEqual({
      quota: 250000,
      expected_user_id: walletUser.id,
    })
  })

  test('copies the real sign-up link generated from the affiliate code', async () => {
    vi.mocked(getTopupInfo).mockResolvedValue({
      success: true,
      data: onlineTopupInfo,
    })

    renderRewards()

    const user = userEvent.setup()
    await user.click(
      await screen.findByRole('button', { name: 'Copy referral link' })
    )

    expect(await navigator.clipboard.readText()).toBe(
      `${window.location.origin}/sign-up?aff=wallet-aff`
    )
  })

  test('shows the commission records error state and recovers on retry', async () => {
    vi.mocked(getTopupInfo).mockResolvedValue({
      success: true,
      data: onlineTopupInfo,
    })
    vi.mocked(getReferralRewards)
      .mockResolvedValueOnce({ success: false, message: 'records unavailable' })
      .mockResolvedValue({ success: true, data: referralRewards })

    renderRewards()
    await userEvent.click(
      await screen.findByRole('button', { name: 'Commission Records' })
    )

    expect(
      (await screen.findAllByText('Oops! Something went wrong'))[0]
    ).toBeInTheDocument()
    expect(
      screen.queryByText(
        'No commission records yet. Invite friends to recharge and they will appear here.'
      )
    ).not.toBeInTheDocument()

    await userEvent.setup().click(screen.getByRole('button', { name: 'Retry' }))

    expect(await screen.findByText('a***')).toBeInTheDocument()
    expect(vi.mocked(getReferralRewards).mock.calls.length).toBeGreaterThan(1)
  })

  test('embeds the native invitation rewards card without legacy standalone referral surfaces', async () => {
    vi.mocked(getTopupInfo).mockResolvedValue({
      success: true,
      data: onlineTopupInfo,
    })

    renderRewards()
    await userEvent.click(
      await screen.findByRole('button', { name: 'Reward Rules' })
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Commission Records' })
    )

    expect(await screen.findByText('Invitation Rewards')).toBeInTheDocument()
    expect(
      screen.getByText(/Earn 5\.0% from every qualifying top-up, with no cap\./)
    ).toBeInTheDocument()
    expect(
      screen.getByDisplayValue(/\/sign-up\?aff=wallet-aff$/)
    ).toBeInTheDocument()
    expect(await screen.findByText('a***')).toBeInTheDocument()
    expect(screen.queryByText('Referral Program')).not.toBeInTheDocument()
    expect(screen.queryByText('Referral History')).not.toBeInTheDocument()
  })

  test.each(['custom amount', 'preset'])(
    'changing %s during a method quote releases loading and cannot open a stale confirmation',
    async (selection) => {
      vi.mocked(getTopupInfo).mockResolvedValue({
        success: true,
        data: onlineTopupInfo,
      })
      renderWallet()
      const amountInput = await screen.findByLabelText('Custom Amount')
      await waitFor(() => expect(amountInput).toHaveDisplayValue('10'))
      await waitFor(() =>
        expect(calculateAmount).toHaveBeenCalledWith({ amount: 10 })
      )
      let resolveMethod!: (
        value: Awaited<ReturnType<typeof calculateAmount>>
      ) => void
      let resolveAmount!: (
        value: Awaited<ReturnType<typeof calculateAmount>>
      ) => void
      vi.mocked(calculateAmount)
        .mockImplementationOnce(
          () =>
            new Promise((resolve) => {
              resolveMethod = resolve
            })
        )
        .mockImplementationOnce(
          () =>
            new Promise((resolve) => {
              resolveAmount = resolve
            })
        )
      const epay = screen.getByRole('button', { name: 'Epay' })
      await userEvent.setup().click(epay)
      expect(epay).toBeDisabled()
      if (selection === 'preset') {
        await userEvent
          .setup()
          .click(screen.getByRole('button', { name: /^50 Pay/ }))
      } else {
        fireEvent.change(amountInput, { target: { value: '20' } })
      }
      const selectedAmount = selection === 'preset' ? 50 : 20
      await waitFor(() =>
        expect(calculateAmount).toHaveBeenLastCalledWith({
          amount: selectedAmount,
        })
      )
      await act(async () => {
        resolveAmount({
          success: true,
          data: '146.5',
          epay_gateway: 'a'.repeat(32),
        })
      })
      await act(async () => {
        resolveMethod({
          success: true,
          data: '73',
          epay_gateway: 'a'.repeat(32),
        })
      })
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
      expect(epay).toBeEnabled()
      expect(screen.getByRole('button', { name: 'Alipay' })).toBeEnabled()
      await userEvent.setup().click(epay)
      const dialog = await screen.findByRole('alertdialog')
      expect(
        within(dialog).getByRole('button', { name: 'Confirm Payment' })
      ).toBeEnabled()
      expect(calculateAmount).toHaveBeenLastCalledWith({
        amount: selectedAmount,
      })
    }
  )
  test('lost acknowledgement survives remount and zero remaining rewards; reopening never auto-transfers', async () => {
    vi.mocked(api.post)
      .mockRejectedValueOnce(new Error('response lost'))
      .mockResolvedValue({ data: { success: true } })
    const first = await openTransfer()
    fireEvent.change(within(first).getByLabelText('Transfer Amount'), {
      target: { value: '0.25' },
    })
    await userEvent.click(
      within(first).getByRole('button', { name: 'Transfer' })
    )
    await within(first).findByRole('button', { name: 'Retry transfer' })
    const submitted = transferCalls()[0]
    cleanup()
    vi.mocked(getWalletSummary).mockResolvedValue({
      success: true,
      data: { ...walletSummary, referral_available_quota: 0 },
    })
    renderRewards()
    await userEvent.click(
      await screen.findByRole('button', { name: 'Transfer to Balance' })
    )
    const second = await screen.findByRole('dialog')
    expect(within(second).getByLabelText('Transfer Amount')).toHaveValue(0.25)
    expect(within(second).getByLabelText('Transfer Amount')).toHaveAttribute(
      'readonly'
    )
    expect(transferCalls()).toHaveLength(1)
    await userEvent.click(
      within(second).getByRole('button', { name: 'Retry transfer' })
    )
    await waitFor(() => expect(transferCalls()).toHaveLength(2))
    expect(transferCalls()[1]).toEqual(submitted)
  })
  test('a failed refresh, recovery and changed summary preserve the open transfer and its draft', async () => {
    const dialog = await openTransfer()
    const input = within(dialog).getByLabelText('Transfer Amount')
    fireEvent.change(input, { target: { value: '0.25' } })
    vi.mocked(getWalletSummary).mockResolvedValue({
      success: false,
      message: 'temporary outage',
    })
    await act(() => refreshWallet())
    await waitFor(() =>
      expect(
        within(dialog).getByRole('button', { name: 'Transfer' })
      ).toBeDisabled()
    )
    expect(input).toHaveValue(0.25)
    vi.mocked(getWalletSummary).mockResolvedValue({
      success: true,
      data: { ...walletSummary, referral_available_quota: 200000 },
    })
    await act(() => refreshWallet())
    await waitFor(() =>
      expect(
        within(dialog).getByRole('button', { name: 'Transfer' })
      ).toBeEnabled()
    )
    expect(input).toHaveValue(0.25)
    expect(transferCalls()).toHaveLength(0)
  })
})
