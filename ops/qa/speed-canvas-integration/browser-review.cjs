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
// Run only after the coordinated build/test gate. All application requests go
// to the actual isolated backend; this script never fulfills mocked API routes.
const fs = require('node:fs')
const path = require('node:path')
const crypto = require('node:crypto')
const { chromium } = require(process.env.QA_PLAYWRIGHT || '/opt/codex/runtimes/codex-primary-runtime/dependencies/node/node_modules/playwright')

const inventory = JSON.parse(fs.readFileSync(path.join(__dirname, 'ui-inventory.json'), 'utf8'))
const fixture = process.env.QA_DATA_FILE ? JSON.parse(fs.readFileSync(process.env.QA_DATA_FILE, 'utf8')) : {}
const base = process.env.QA_BASE_URL || fixture.base_url || 'http://localhost:4300'
const output = process.env.QA_UI_OUTPUT || path.join(__dirname, 'evidence', 'browser')
const executablePath = process.env.QA_CHROMIUM || '/workspace/scratch/c59f0c8a99ab/runtime/browser-deps/usr/lib/chromium/chromium-headless-shell'
const only = process.env.QA_ONLY ? new RegExp(process.env.QA_ONLY) : null
const requestedRoles = process.env.QA_ROLES?.split(',')
const records = fixture.records || {}
const results = []
const roleErrors = {}
const contexts = new Map()
const pages = new Map()
const credentials = Object.fromEntries(['root', 'member', 'agent', 'mfa'].map((role) => [role, {
  ...fixture.users?.[role],
  username: process.env[`QA_${role.toUpperCase()}_USERNAME`] || fixture.users?.[role]?.username,
  password: process.env[`QA_${role.toUpperCase()}_PASSWORD`] || fixture.users?.[role]?.password,
}]))
fs.mkdirSync(output, { recursive: true })

function cleanUrl(value) {
  try {
    const url = new URL(value, base)
    for (const key of ['code', 'state', 'token', 'key', 'secret']) if (url.searchParams.has(key)) url.searchParams.set(key, '[redacted]')
    url.hash = ''
    return url.href
  } catch { return String(value).split('#')[0] }
}

function writeResults() {
  const counts = results.reduce((acc, row) => { acc[row.status] = (acc[row.status] || 0) + 1; return acc }, {})
  fs.writeFileSync(path.join(output, 'results.json'), JSON.stringify({
    started_at: startedAt, updated_at: new Date().toISOString(), base_url: base,
    source_inventory: inventory.summary, filtered_run: Boolean(only || requestedRoles),
    reviewed_entries: results.length, counts, role_errors: roleErrors, results,
  }, null, 2))
}

function totp(secret) {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'
  let bits = ''
  for (const char of String(secret).toUpperCase().replace(/=+$/, '')) {
    const index = alphabet.indexOf(char)
    if (index < 0) throw new Error('Invalid QA TOTP fixture')
    bits += index.toString(2).padStart(5, '0')
  }
  const key = Buffer.from((bits.match(/.{8}/g) || []).map((byte) => parseInt(byte, 2)))
  const counter = Buffer.alloc(8)
  counter.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30_000)))
  const digest = crypto.createHmac('sha1', key).update(counter).digest()
  const offset = digest[digest.length - 1] & 15
  return String((digest.readUInt32BE(offset) & 0x7fffffff) % 1_000_000).padStart(6, '0')
}

async function login(page, user, finishMfa = true) {
  if (!user?.username || !user?.password) throw new Error('Missing real QA login credentials')
  await page.goto(`${base}/sign-in`, { waitUntil: 'domcontentloaded' })
  const username = page.locator('input[name="username"]')
  await username.waitFor({ state: 'visible', timeout: 30_000 })
  await username.fill(user.username)
  await page.locator('input[name="password"]').fill(user.password)
  for (const checkbox of await page.getByRole('checkbox').all()) {
    if (await checkbox.isVisible() && await checkbox.isEnabled() && !(await checkbox.isChecked())) await checkbox.check()
  }
  await page.locator('form button[type="submit"]').first().click()
  await page.waitForURL((url) => !url.pathname.includes('sign-in'), { timeout: 30_000 })
  if (page.url().includes('/otp') && finishMfa) {
    const input = page.locator('input[autocomplete="one-time-code"], input[inputmode="numeric"]').first()
    await input.waitFor({ state: 'visible' })
    await input.fill(totp(user.totp_secret || user.secret))
    await page.getByRole('button', { name: /Verify|Continue|验证|驗證|继续|繼續/i }).last().click()
    await page.waitForURL((url) => !['/otp', '/sign-in'].includes(url.pathname), { timeout: 30_000 })
  }
}

async function contextFor(role) {
  if (roleErrors[role]) throw new Error(roleErrors[role])
  if (contexts.has(role)) return { context: contexts.get(role), page: pages.get(role) }
  const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, locale: 'zh-CN', timezoneId: 'Asia/Shanghai', ignoreHTTPSErrors: true, reducedMotion: 'reduce' })
  await context.addInitScript(() => localStorage.setItem('i18nextLng', 'en'))
  const page = await context.newPage()
  page.setDefaultTimeout(5000)
  if (role !== 'guest') {
    try { await login(page, credentials[role]) }
    catch (error) { roleErrors[role] = `Real UI login failed: ${error.message}`; await context.close(); throw error }
  }
  contexts.set(role, context)
  pages.set(role, page)
  return { context, page }
}

function resolvedPageUrl(row) {
  if (row.path === '/setup') return records.setup_url || null
  if (row.path === '/reset') return records.reset_urls?.reset || null
  if (row.path === '/user/reset') return records.reset_urls?.reset_alias || records.reset_urls?.user_reset || null
  if (row.path === '/agent-pay/$publicID') {
    if (records.payment_url) return records.payment_url
    if (!records.payment_public_id || !records.payment_token) return null
    return `${base}/agent-pay/${encodeURIComponent(records.payment_public_id)}#token=${encodeURIComponent(records.payment_token)}`
  }
  if (row.path === '/pricing/$modelId') return records.model_id ? `${base}/pricing/${encodeURIComponent(records.model_id)}` : null
  if (row.category === 'protocol') return records.protocol_urls?.[row.path] || null
  if (row.path === '/canvas-link') {
    const callback = records.canvas_callback || `${records.canvas_url || 'http://localhost:4301'}/api/auth/callback`
    return `${base}/canvas-link?redirect_uri=${encodeURIComponent(callback)}&state=qa-ui-consent-12345678901234567890`
  }
  return `${base}${row.path}`
}

async function settle(page) {
  await page.locator('body').waitFor({ state: 'visible' })
  await page.waitForFunction(() => document.body.innerText.trim().length > 30, { timeout: 30_000 })
  await page.waitForTimeout(700)
  const loading = page.getByText(/^(Loading\.\.\.|加载中[.…]*|載入中[.…]*)$/)
  if (await loading.count()) await loading.first().waitFor({ state: 'hidden', timeout: 12_000 }).catch(() => {})
}

async function navigate(page, url) {
  const target = new URL(url, base)
  const current = new URL(page.url())
  if (current.origin === target.origin) {
    const local = `${target.pathname}${target.search}${target.hash}`
    const anchor = page.locator('a').filter({ has: undefined })
    const exact = anchor.locator(`xpath=self::a[@href=${JSON.stringify(local)}]`)
    if (await exact.count() && await exact.first().isVisible()) {
      await exact.first().click()
      await settle(page)
      return 'visible-link'
    }
  }
  await page.goto(url, { waitUntil: 'domcontentloaded', timeout: 30_000 })
  await settle(page)
  return 'direct-route'
}

async function dismissOverlay(page) {
  await page.keyboard.press('Escape')
  const dialog = page.locator('[role="dialog"], [role="alertdialog"]').last()
  if (await dialog.count() && await dialog.isVisible()) {
    const cancel = dialog.getByRole('button', { name: /^(Cancel|Close|Done|取消|关闭|關閉|完成)$/i }).first()
    if (await cancel.count() && await cancel.isVisible() && await cancel.isEnabled()) await cancel.click()
  }
  await page.waitForTimeout(120)
}

async function exercise(page, row) {
  const clicked = []
  const scope = (await page.locator('main').count()) ? page.locator('main').first() : page.locator('body')
  // Opening the form/dialog is reversible. Do not submit a financial mutation
  // or external OAuth action through a generic crawler.
  const safeNames = /^(Add(?: |$)|New(?: |$)|Create(?: |$)|Edit(?: |$)|Filter(?:s| |$)|Columns$|Details$|Configure(?: |$)|Advanced settings$|Generate secret$|Rotate secret$|Deactivate previous secret$|诊断|创建|新增|添加|编辑|篩選|筛选|高级设置|進階設定)/i
  const candidates = await scope.getByRole('button').all()
  for (const button of candidates) {
    if (clicked.length >= 4) break
    if (!(await button.isVisible().catch(() => false)) || !(await button.isEnabled().catch(() => false))) continue
    const name = (await button.innerText().catch(() => '')).trim()
    if (!safeNames.test(name) || /(?:delete|remove|refund|withdraw|pay|send|revoke|submit|save)/i.test(name)) continue
    const before = page.url()
    await button.click({ timeout: 3000 }).catch(() => {})
    await page.waitForTimeout(200)
    clicked.push({ type: 'button', name, dialog: await page.locator('[role="dialog"], [role="alertdialog"]').count() > 0 })
    await dismissOverlay(page)
    if (page.url() !== before) { await page.goto(before, { waitUntil: 'domcontentloaded' }); await settle(page); break }
  }
  const tabs = await scope.getByRole('tab').all()
  for (const tab of tabs.slice(0, 8)) {
    if (!(await tab.isVisible().catch(() => false)) || !(await tab.isEnabled().catch(() => false))) continue
    const name = (await tab.innerText()).trim()
    await tab.click()
    await page.waitForTimeout(200)
    clicked.push({ type: 'tab', name })
  }
  for (const control of (await scope.getByRole('combobox').all()).slice(0, 5)) {
    if (!(await control.isVisible().catch(() => false)) || !(await control.isEnabled().catch(() => false))) continue
    await control.click()
    clicked.push({ type: 'select', name: (await control.innerText().catch(() => '')).trim() })
    await dismissOverlay(page)
  }
  const copy = scope.getByRole('button', { name: /Copy|复制|複製/i }).first()
  if (await copy.count() && await copy.isVisible() && await copy.isEnabled()) {
    await copy.click()
    clicked.push({ type: 'copy', name: (await copy.innerText()).trim() || 'copy-control' })
  }
  if (row.category === 'guide') {
    const headingLink = scope.locator('a[href^="#"]').first()
    if (await headingLink.count() && await headingLink.isVisible()) { await headingLink.click(); clicked.push({ type: 'article-anchor', name: await headingLink.innerText() }) }
  }
  return clicked
}

async function viewState(page) {
  return page.evaluate(() => {
    const body = document.body
    const inputs = [...document.querySelectorAll('input,textarea,select')]
    const buttons = [...document.querySelectorAll('button')].filter((node) => node.getBoundingClientRect().height > 0)
    return {
      title: document.title,
      text: body.innerText.slice(0, 14_000),
      headings: [...document.querySelectorAll('h1,h2,h3,[data-slot="card-title"]')].map((node) => node.textContent?.trim()).filter(Boolean),
      visible_buttons: buttons.map((node) => ({ label: node.innerText.trim() || node.getAttribute('aria-label'), disabled: node.disabled })),
      form_controls: inputs.map((node) => ({ name: node.name, type: node.type, has_label: Boolean(node.labels?.length || node.getAttribute('aria-label') || node.getAttribute('aria-labelledby')) })),
      viewport_width: window.innerWidth,
      document_width: document.documentElement.scrollWidth,
      overflow: document.documentElement.scrollWidth > window.innerWidth + 4,
    }
  })
}

async function reviewRow(row) {
  const start = Date.now()
  const result = { id: row.id, path: row.path, role: row.primary_role, category: row.category, status: 'pending', actions: [], errors: [], api_errors: [] }
  let temporaryContext
  let page
  const onError = (error) => result.errors.push(String(error.message || error).slice(0, 1500))
  const onResponse = (response) => {
    if (response.status() >= 400 && /\/(?:api|public-api)\//.test(response.url())) result.api_errors.push({ status: response.status(), url: cleanUrl(response.url()) })
  }
  try {
    const url = resolvedPageUrl(row)
    if (!url && row.path !== '/otp') {
      result.status = 'blocked-fixture'
      result.reason = `Required fixture: ${row.dependencies}`
      return result
    }
    if (row.path === '/otp') {
      if (!credentials.mfa.username) { result.status = 'blocked-fixture'; result.reason = 'Missing real MFA login fixture'; return result }
      temporaryContext = await browser.newContext({ viewport: { width: 1440, height: 1000 }, ignoreHTTPSErrors: true, reducedMotion: 'reduce' })
      page = await temporaryContext.newPage()
      await login(page, credentials.mfa, false)
      result.navigation = 'real-mfa-login'
    } else {
      ;({ page } = await contextFor(row.primary_role))
      page.on('pageerror', onError)
      page.on('response', onResponse)
      result.navigation = await navigate(page, url)
    }
    result.final_url = cleanUrl(page.url())
    const actualPath = new URL(page.url()).pathname.replace(/\/$/, '') || '/'
    const expectedPath = new URL(url || `${base}/otp`, base).pathname.replace(/\/$/, '') || '/'
    if (actualPath !== expectedPath) {
      result.status = 'unexpected-redirect'
      result.reason = `Expected ${expectedPath}, received ${actualPath}`
    }
    result.desktop_before = await viewState(page)
    result.actions = await exercise(page, row)
    await page.screenshot({ path: path.join(output, `${row.id}-${row.primary_role}-desktop.png`), fullPage: true })
    await page.setViewportSize({ width: 390, height: 844 })
    await page.waitForTimeout(180)
    result.mobile = await viewState(page)
    const mobileMenu = page.getByRole('button', { name: /Toggle Sidebar|Open menu|Toggle menu|打开菜单|開啟選單|打开侧栏|切换侧边栏/i }).first()
    if (await mobileMenu.count() && await mobileMenu.isVisible()) {
      await mobileMenu.click()
      result.actions.push({ type: 'mobile-menu', name: (await mobileMenu.innerText()).trim() || 'navigation-toggle' })
      await page.screenshot({ path: path.join(output, `${row.id}-${row.primary_role}-mobile-menu.png`), fullPage: true })
      await dismissOverlay(page)
    }
    await page.screenshot({ path: path.join(output, `${row.id}-${row.primary_role}-mobile.png`), fullPage: true })
    await page.setViewportSize({ width: 1440, height: 1000 })
    if (result.status === 'pending') {
      const body = result.desktop_before.text
      if (row.category !== 'error' && /Oops! Something went wrong|Internal Server Error|Permission denied|403 Forbidden|Cannot read properties|Application error/i.test(body)) result.status = 'error-state'
      else if (result.errors.length) result.status = 'javascript-error'
      else if (result.mobile.overflow || result.desktop_before.overflow) result.status = 'layout-overflow'
      else if (result.api_errors.some((error) => error.status >= 500)) result.status = 'backend-error'
      else result.status = 'reviewed'
    }
    result.screenshots = [`${row.id}-${row.primary_role}-desktop.png`, `${row.id}-${row.primary_role}-mobile.png`]
    return result
  } catch (error) {
    result.status = 'review-error'
    result.reason = error.message
    if (page) await page.screenshot({ path: path.join(output, `${row.id}-${row.primary_role}-failure.png`), fullPage: true }).catch(() => {})
    return result
  } finally {
    if (page) { page.off('pageerror', onError); page.off('response', onResponse) }
    if (temporaryContext) await temporaryContext.close()
    result.duration_ms = Date.now() - start
  }
}

async function reviewAccessMatrix() {
  const targets = ['/system-settings/auth/canvas', '/system-settings/billing/speed', '/channels', '/users', '/invoice-management', '/agent-platform/finance', '/redemption-codes']
  for (const role of ['guest', 'member']) {
    const { page } = await contextFor(role)
    for (const target of targets) {
      const record = { id: `access-${role}-${target.replace(/\W+/g, '-')}`, path: target, role, category: 'access', status: 'pending' }
      try {
        await navigate(page, `${base}${target}`)
        const location = new URL(page.url()).pathname
        record.final_url = cleanUrl(page.url())
        record.status = location === (role === 'guest' ? '/sign-in' : '/403') ? 'access-correct' : 'access-unexpected'
      } catch (error) { record.status = 'review-error'; record.reason = error.message }
      results.push(record)
      writeResults()
    }
  }
}

let browser
const startedAt = new Date().toISOString()
;(async () => {
  browser = await chromium.launch({ executablePath, headless: true, args: ['--no-sandbox', '--disable-dev-shm-usage'] })
  const selected = inventory.pages.filter((row) => (!only || only.test(row.path)) && (!requestedRoles || requestedRoles.includes(row.primary_role)))
  for (const row of selected) {
    const result = await reviewRow(row)
    results.push(result)
    writeResults()
    console.log(`[ui ${results.length}/${selected.length}] ${row.primary_role} ${row.path}: ${result.status}`)
  }
  if (!only && !requestedRoles) await reviewAccessMatrix()
  for (const context of contexts.values()) await context.close()
  await browser.close()
  writeResults()
  console.log(`UI evidence: ${output}/results.json`)
})().catch(async (error) => {
  console.error(`UI review stopped: ${error.message}`)
  writeResults()
  if (browser) await browser.close()
  process.exitCode = 1
})
